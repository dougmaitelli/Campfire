//go:build !production

package devmock

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"campfire/internal/campfire/cli"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/integrations"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	fixture "campfire/internal/devfixture/integrations"
	"campfire/internal/devspark"
	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

func TestResetWorldWithRestrictedGameDirectories(t *testing.T) {
	world := filepath.Join(t.TempDir(), "mock")

	protected := filepath.Join(world, "sparks", "nested")
	if err := os.MkdirAll(protected, 0700); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(protected, "link")); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(protected, 0000); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(protected, 0700) })

	if err := run(t.Context(), []string{"reset"}, world, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(world); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reset left a partial world: %v", err)
	}

	if data, err := os.ReadFile(filepath.Join(outside, "keep")); err != nil || string(data) != "keep" {
		t.Fatalf("reset touched the link target: %q, %v", data, err)
	}
}

func TestResetStopsAtBindMountedGameDirectory(t *testing.T) {
	world, external := t.TempDir(), t.TempDir()

	mount := filepath.Join(world, "sparks", "game", "data")
	if err := os.MkdirAll(mount, 0700); err != nil {
		t.Fatal(err)
	}

	keep := filepath.Join(external, "world.save")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := unix.Mount(external, mount, "", unix.MS_BIND, ""); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			t.Skip("bind mount requires mount privileges")
		}

		t.Fatal(err)
	}
	defer func() {
		if err := unix.Unmount(mount, unix.MNT_DETACH); err != nil {
			t.Fatal(err)
		}
	}()

	if err := run(t.Context(), []string{"reset"}, world, nil); !errors.Is(err, unix.EXDEV) && !errors.Is(err, unix.EBUSY) {
		t.Fatalf("reset did not stop at mount: %v", err)
	}

	if data, err := os.ReadFile(keep); err != nil || string(data) != "keep" {
		t.Fatalf("reset changed external save: %q, %v", data, err)
	}
}

func TestRunnerAndResetRefuseAttachedWorld(t *testing.T) {
	ctx := t.Context()
	world := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(world, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	r, err := devspark.Open(ctx, db.ORM(), devspark.Options{Directory: filepath.Join(world, "sparks")})
	if err != nil {
		_ = db.Close()

		t.Fatal(err)
	}

	for _, args := range [][]string{nil, {"reset"}} {
		err := run(ctx, args, world, func(context.Context, []string, cli.StartupOptions) error {
			return errors.New("duplicate runner reached CLI initialization")
		})
		if !errors.Is(err, devfixture.ErrWorldInUse) {
			t.Errorf("campfire-mock %v: got %v, want world in use", args, err)
		}
	}

	if _, err := os.Stat(filepath.Join(world, "panel.db")); err != nil {
		t.Errorf("reset touched active panel database: %v", err)
	}

	r.Close()

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	if err := run(ctx, []string{"reset"}, world, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(world); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reset after shutdown left world: %v", err)
	}
}

func TestRunnerWorldLeaseSpansInitializationAndShutdown(t *testing.T) {
	ctx := t.Context()
	world := t.TempDir()

	sparks := filepath.Join(world, "sparks")
	if err := os.Mkdir(sparks, 0700); err != nil {
		t.Fatal(err)
	}

	foreign := filepath.Join(sparks, "unrecognized")
	if err := os.WriteFile(foreign, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	// The isolated runner unsets panel environment variables on startup.
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok && strings.HasPrefix(k, "CAMPFIRE_") {
			t.Setenv(k, v)
		}
	}

	start := func(ctx context.Context, _ []string, opts cli.StartupOptions) error {
		db, err := database.Open(ctx, filepath.Join(world, "panel.db"))
		if err != nil {
			return err
		}

		auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))

		r, initErr := opts.Initialize(ctx, db, auth)
		if closer, ok := r.(interface{ Close() }); initErr == nil && ok {
			closer.Close()
		}

		// The runtime has finished its teardown but the CLI still owns the
		// database. Even after a failed initialization, reset must not enter.
		if err := run(ctx, []string{"reset"}, world, nil); !errors.Is(err, devfixture.ErrWorldInUse) {
			t.Errorf("reset while the panel DB is open: %v", err)
		}

		return errors.Join(initErr, db.Close())
	}
	if err := run(ctx, nil, world, start); err == nil || errors.Is(err, devfixture.ErrWorldInUse) {
		t.Fatalf("expected initialization failure for unrecognized Spark data: %v", err)
	}

	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}

	if err := run(ctx, nil, world, start); err != nil {
		t.Fatalf("retry after fixing the directory: %v", err)
	}
}

func TestMockRestartDoesNotEditNewDiscordMessageWithRetainedCardID(t *testing.T) {
	world := t.TempDir()

	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok && strings.HasPrefix(k, "CAMPFIRE_") {
			t.Setenv(k, v)
		}
	}

	for pass := range 2 {
		err := run(t.Context(), nil, world, func(ctx context.Context, _ []string, opts cli.StartupOptions) error {
			db, err := database.Open(ctx, filepath.Join(world, "panel.db"))
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()

			r, err := opts.Initialize(ctx, db, service.NewAuthService(repository.NewAuthRepository(db.ORM())))
			if err != nil {
				return err
			}

			spark, ok := r.(*devspark.Runtime)
			if !ok {
				return fmt.Errorf("expected development Spark runtime, got %T", r)
			}
			defer spark.Close()

			var binding database.ServerIntegration
			if err := db.ORM().Where("server_id = ? AND destination_id = ?", "survival", "400").Take(&binding).Error; err != nil {
				return err
			}

			card := integrations.LiveCard{Name: "Survival"}
			if pass == 0 {
				id, err := opts.Discord.CreateCard(ctx, fixture.DiscordToken, "400", "survival-card", card)
				if err != nil {
					return err
				}

				return db.ORM().Model(&binding).Update("external_message_id", id).Error
			}

			if binding.ExternalMessageID == "" {
				return errors.New("missing retained live card")
			}

			if err := opts.Discord.TestMessage(ctx, fixture.DiscordToken, "200", "400"); err != nil {
				return err
			}

			found, err := opts.Discord.EditCard(ctx, fixture.DiscordToken, "400", binding.ExternalMessageID, "survival-card", card)
			if found {
				return fmt.Errorf("stale live card %s edited a new message in its channel", binding.ExternalMessageID)
			}

			return err
		})
		if err != nil {
			t.Fatalf("startup %d: %v", pass+1, err)
		}
	}
}

func TestDeveloperWorldReopenPreservesEditsAndExamples(t *testing.T) {
	ctx := t.Context()

	world, err := devfixture.LockDirectory(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer world.Close()

	path := filepath.Join(world.Path(), "panel.db")

	var (
		serverCount, backupCount int64
		archive                  []byte
	)

	for pass := range 3 {
		db, err := database.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}

		r, err := openWorld(ctx, db.ORM(), service.NewAuthService(repository.NewAuthRepository(db.ORM())), world)
		if err != nil {
			t.Fatal(err)
		}

		var servers, backups int64
		if err := db.ORM().Model(&database.Server{}).Count(&servers).Error; err != nil {
			t.Fatal(err)
		}

		if err := db.ORM().Model(&database.Backup{}).Count(&backups).Error; err != nil {
			t.Fatal(err)
		}

		if pass == 0 {
			serverCount, backupCount = servers, backups
		} else if servers != serverCount || backups != backupCount {
			t.Fatal("examples duplicated on restart", servers, backups)
		}

		op := func(q model.FileRequest) model.FileResult {
			t.Helper()

			q.ServerID = "survival"

			res, err := r.Files(ctx, "mock-europe", q)
			if err != nil {
				t.Fatal(err)
			}

			return res
		}
		cfg := op(model.FileRequest{Operation: model.FileOperationRead, Path: "server.properties"})

		snapshot := op(model.FileRequest{Operation: model.FileOperationBackupRead, Path: "mock-nightly.tar.gz"})
		if pass == 0 {
			if len(snapshot.Data) == 0 {
				t.Fatal("empty initial backup")
			}

			archive = snapshot.Data
			op(model.FileRequest{Operation: model.FileOperationWrite, Path: "server.properties", Revision: cfg.Revision, Data: []byte("motd=edited\n")})
		} else if string(cfg.Data) != "motd=edited\n" || !bytes.Equal(archive, snapshot.Data) {
			t.Fatal("restart changed developer files or backup bytes")
		}

		r.Close()

		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
