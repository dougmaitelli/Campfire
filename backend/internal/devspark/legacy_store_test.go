//go:build !production

package devspark

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

// Construct the old table layout, not a fresh database using today's structs.
// Both an existing world and a legacy (file-map, not blob) backup must survive.
func TestOpenPreservesLegacyVolumePlacementAndArchive(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "mock.db")
	root := filepath.Join(filepath.Dir(path), "sparks")
	at := time.Date(2025, 1, 9, 10, 0, 0, 0, time.UTC)

	db, err := database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}

	registerTestSparks(t, db.ORM(), "chosen-node", "wrong-node")

	for _, statement := range []string{
		`CREATE TABLE runtime_records (server_id text PRIMARY KEY, spark_id text, state text, files text, file_modes text)`,
		`INSERT INTO runtime_records VALUES ('custom','chosen-node','stopped','{"start.sh":"echo edited","world/data":"\u0000archive:/wAB"}','{"start.sh":493}')`,
		`CREATE TABLE mock_backups (server_id text, name text, files text, created_at datetime, PRIMARY KEY(server_id,name))`,
	} {
		if err := db.ORM().Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.ORM().Exec(`INSERT INTO mock_backups VALUES ('custom','old.tar.gz','{"start.sh":"saved","world/data":"\u0000archive:/wAB"}',?)`, at).Error; err != nil {
		t.Fatal(err)
	}

	// Unlike a game-file read, the old backup encoder archived the string
	// marker itself. This is the byte identity the catalog advertised.
	want, err := devfixture.Archive(map[string]string{"start.sh": "saved", "world/data": "\x00archive:/wAB"}, at)
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(want)

	catalog := database.Backup{ID: "old", Name: "old.tar.gz", Local: true, LocalStore: "spark:chosen-node", LocalKey: "custom/old.tar.gz", Size: int64(len(want)), Digest: hex.EncodeToString(sum[:])}
	if err := db.ORM().Create(&catalog).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for pass := range 2 {
		db, err := database.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}

		r, err := Open(ctx, db.ORM(), Options{Directory: root})
		if err != nil {
			t.Fatal(err)
		}

		op := func(op model.FileOperation, name string) model.FileResult {
			t.Helper()

			res, err := r.Files(ctx, "chosen-node", model.FileRequest{ServerID: "custom", Operation: op, Path: name})
			if err != nil {
				t.Fatal(err)
			}

			return res
		}
		if pass == 0 {
			// The oldest snapshot has no executable deployment. Retain its
			// archive custody and accept the next real delivery, not a guess.
			if res := op(model.FileOperationBackupRead, "old.tar.gz"); !bytes.Equal(res.Data, want) {
				t.Fatal("orphaned backup lost")
			}

			if _, err := r.Deploy(ctx, "chosen-node", deployment("chosen-node", "custom")); err != nil {
				t.Fatal(err)
			}
		}

		if res := fileOn(t, r, "chosen-node", model.FileOperationReadChunk, model.FileRequest{ServerID: "custom", Path: "world/data"}); !bytes.Equal(res.Data, []byte{255, 0, 1}) {
			t.Fatalf("binary game file: %x", res.Data)
		}

		if res := op(model.FileOperationRead, "start.sh"); string(res.Data) != "echo edited" {
			t.Fatalf("edited game file: %q", res.Data)
		}

		if res := op(model.FileOperationList, "."); !hasEntryMode(res.Entries, "start.sh", 0755) {
			t.Fatalf("persisted permissions: %+v", res)
		}

		res := op(model.FileOperationBackupRead, "old.tar.gz")

		digest := sha256.Sum256(res.Data)
		if res.Size != catalog.Size || hex.EncodeToString(digest[:]) != catalog.Digest || !bytes.Equal(res.Data, want) {
			t.Fatal("legacy archive no longer matches its catalog identity")
		}

		if _, err := r.Files(ctx, "wrong-node", model.FileRequest{ServerID: "custom", Operation: model.FileOperationRead, Path: "start.sh"}); err == nil {
			t.Fatal("volume readable from a different Spark")
		}

		if pass == 1 {
			op(model.FileOperationDelete, "world/data")
			action(t, r, "chosen-node", model.RuntimeRequest{ServerID: "custom", Action: model.ServerActionRestore, OperationID: "restore-old", Content: "old.tar.gz"})
			awaitSuccess(t, r, "chosen-node", "custom")

			if got := fileOn(t, r, "chosen-node", model.FileOperationReadChunk, model.FileRequest{ServerID: "custom", Path: "world/data"}); !bytes.Equal(got.Data, []byte{255, 0, 1}) {
				t.Fatalf("restored legacy save: %x", got.Data)
			}

			if got := op(model.FileOperationRead, "start.sh"); string(got.Data) != "saved" {
				t.Fatalf("restored start script: %q", got.Data)
			}

			var stored database.Backup
			if err := db.ORM().Take(&stored, "id = ?", catalog.ID).Error; err != nil {
				t.Fatal(err)
			}

			if stored.LocalStore != catalog.LocalStore || stored.LocalKey != catalog.LocalKey || stored.Digest != catalog.Digest || stored.Size != catalog.Size || !bytes.Equal(op(model.FileOperationBackupRead, catalog.Name).Data, want) {
				t.Fatal("restore changed archive custody or downloadable bytes")
			}
		}

		r.Close()

		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLegacySavedataRestoreFitsDecodedAllocation(t *testing.T) {
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "spark")

	d := deployment("spark", "game")
	d.Configuration.DiskMB = 1
	record := newRecord("spark", d)
	record.State = model.RuntimeStateStopped

	const literal = "\x00archive:YWJj"

	record.Files = fileTree{"config": literal}

	// 768 KiB of logical data fits alongside config; the historical member
	// is already over the entire 1 MiB allocation before config is included.
	backup := backupRecord{
		ServerID: d.ServerID, Name: "savedata-world.tar.gz", CreatedAt: time.Unix(1730000000, 0).UTC(),
		Files:   map[string]string{"world/": "", "world/save": encodedFilePrefix + strings.Repeat("/", 1<<20)},
		Options: model.BackupOptions{Mode: model.BackupModeSavedata, Paths: []model.SavedataPath{{Path: "world", Required: true}}},
	}
	insertLegacyRows(t, db, &record, &backup)

	r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	lifecycleAction(t, r, model.ServerActionRestore, "restore-world", backup.Name)
	awaitSuccess(t, r, "spark", d.ServerID)

	q := model.FileRequest{ServerID: d.ServerID, Path: "world/save", Offset: 768<<10 - 2}
	if got := fileOn(t, r, "spark", model.FileOperationReadChunk, q); !bytes.Equal(got.Data, []byte{255, 255}) {
		t.Fatalf("restored save tail: %x", got.Data)
	}

	if got := fileOn(t, r, "spark", model.FileOperationReadChunk, model.FileRequest{ServerID: d.ServerID, Path: "config"}); string(got.Data) != literal {
		t.Fatalf("unselected config changed: %x", got.Data)
	}
}

func hasEntryMode(entries []model.FileEntry, name string, mode uint32) bool {
	for _, entry := range entries {
		if entry.Name == name && entry.Mode == mode {
			return true
		}
	}

	return false
}
