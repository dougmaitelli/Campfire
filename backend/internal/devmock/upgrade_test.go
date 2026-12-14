//go:build !production

package devmock

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"campfire/internal/campfire/cli"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	"campfire/internal/devspark"
	"campfire/internal/shared/model"
)

// The fixture is sqlite3's complete .dump after the v1.6.0 (90a8c5b)
// campfire-mock startup initializer returned on an empty world. No panel or
// Spark rows were filtered. To compact it, before .dump run inside BEGIN:
//
//	UPDATE mock_backups SET files=replace(files,json_extract(files,'$."world/mock-snapshot-data.txt"'),
//	  '@padding:' || server_id || '/' || replace(replace(name,'full-',''),'savedata-','') || '@');
//
// Pipe the dump to gzip -n -9, then roll back. The only substitution encodes
// six deterministic pseudo-random strings; check the ORIGINAL dump digest
// after expansion, so changes to today's fixture generator cannot mask drift.
func restorePreviousWorld(t *testing.T, path string) {
	t.Helper()

	file, err := os.Open("testdata/v1.6.0.sql.gz")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = file.Close() }()

	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = reader.Close() }()

	packed, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}

	dump := regexp.MustCompile(`@padding:([a-z]+)/([a-z.-]+)@`).ReplaceAllStringFunc(string(packed), func(token string) string {
		server, name, _ := strings.Cut(token[len("@padding:"):len(token)-1], "/")
		return devfixture.BackupFiles(map[string]string{}, server, name)["world/mock-snapshot-data.txt"]
	})
	if fmt.Sprintf("%x", sha256.Sum256([]byte(dump))) != "a775668633ad7927a2f024ce53bf30f82e6b16efb63cceca9ed5e3fe7d9e6545" {
		t.Fatal("fixture differs from original v1.6.0 seed dump")
	}

	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(t.Context(), dump); err != nil {
		t.Fatal(err)
	}
}

func TestPreviousReleaseWorldUpgradeAndReopen(t *testing.T) {
	ctx := t.Context()
	world := t.TempDir()
	path := filepath.Join(world, "panel.db")
	restorePreviousWorld(t, path)

	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok && strings.HasPrefix(k, "CAMPFIRE_") {
			t.Setenv(k, v)
		}
	}

	var (
		history    []database.ServerJob
		inventory  []string
		running    []struct{ ServerID, SparkID string }
		backupHash [32]byte
	)

	for pass := range 2 {
		err := run(ctx, nil, world, func(ctx context.Context, _ []string, opts cli.StartupOptions) error {
			db, err := database.Open(ctx, path)
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()

			orm := db.ORM()
			if pass == 0 {
				if err := orm.Order("id").Find(&history).Error; err != nil {
					return err
				}

				if err := orm.Model(&database.Server{}).Order("id").Pluck("id", &inventory).Error; err != nil {
					return err
				}
				// The previous host reported every running game ready, even if its
				// original startup line was no longer in the retained console.
				if err := orm.Table("runtime_records").Select("server_id, spark_id").Where("state = ?", model.RuntimeStateRunning).Scan(&running).Error; err != nil {
					return err
				}

				// A developer's pre-upgrade game data, not a fresh seed's default.
				if err := orm.Exec(`UPDATE runtime_records SET files=json_set(files,'$."server.properties"',?) WHERE server_id='survival'`, "motd=before migration\n").Error; err != nil {
					return err
				}
			}

			runtime, err := opts.Initialize(ctx, db, service.NewAuthService(repository.NewAuthRepository(orm)))
			if err != nil {
				return err
			}

			r, ok := runtime.(*devspark.Runtime)
			if !ok {
				return fmt.Errorf("expected in-process Spark, got %T", runtime)
			}
			defer r.Close()

			var jobs []database.ServerJob
			if err := orm.Order("id").Find(&jobs).Error; err != nil {
				return err
			}

			if !reflect.DeepEqual(jobs, history) {
				return fmt.Errorf("panel job history changed on startup %d", pass+1)
			}

			var ids []string
			if err := orm.Model(&database.Server{}).Order("id").Pluck("id", &ids).Error; err != nil {
				return err
			}

			if !reflect.DeepEqual(ids, inventory) {
				return fmt.Errorf("inventory changed: %v", ids)
			}

			for _, game := range running {
				status, err := r.Action(ctx, game.SparkID, model.RuntimeRequest{ServerID: game.ServerID, Action: model.ServerActionStatus})
				if err != nil || status.State != model.RuntimeStateRunning || !status.Ready {
					return fmt.Errorf("previously ready server %s on startup %d: state=%s ready=%t err=%w", game.ServerID, pass+1, status.State, status.Ready, err)
				}
			}

			q := model.FileRequest{ServerID: "survival", Operation: model.FileOperationRead, Path: "server.properties"}

			cfg, err := r.Files(ctx, "mock-europe", q)
			if err != nil {
				return err
			}

			want := "motd=before migration\n"
			if pass != 0 {
				want = "motd=after migration\n"
			}

			if string(cfg.Data) != want {
				return fmt.Errorf("survival config = %q, want %q", cfg.Data, want)
			}

			q.Path, q.Operation = "mock-nightly.tar.gz", model.FileOperationBackupRead

			archive, err := r.Files(ctx, "mock-europe", q)
			if err != nil {
				return err
			}

			if archive.Size == 0 || int64(len(archive.Data)) != archive.Size {
				return fmt.Errorf("incomplete migrated fixture backup: read %d of %d bytes", len(archive.Data), archive.Size)
			}

			sum := sha256.Sum256(archive.Data)
			if pass == 0 {
				backupHash = sum
				_, err = r.Files(ctx, "mock-europe", model.FileRequest{ServerID: "survival", Operation: model.FileOperationWrite, Path: "server.properties", Revision: cfg.Revision, Data: []byte("motd=after migration\n")})

				return err
			}

			if sum != backupHash {
				return fmt.Errorf("reopen changed migrated backup")
			}

			return nil
		})
		if err != nil {
			t.Fatalf("startup %d: %v", pass+1, err)
		}
	}
}
