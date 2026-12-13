//go:build !production

package devspark

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/app"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Checking the final schema would miss a simulator created, populated and dropped
// in one transaction. Watch all statements from Open through publication instead.
type freshWorldSQL struct {
	logger.Interface
	t *testing.T
}

func (l freshWorldSQL) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()

	sql = strings.ToLower(sql)
	for _, table := range []string{"runtime_records", "mock_backups", "mock_transfers", "transfer_deployments"} {
		if strings.Contains(sql, table) {
			l.t.Errorf("fresh world accessed retired simulator table %s", table)
		}
	}
}

func freshWorldAuth(t *testing.T, tx *gorm.DB) (*service.AuthService, service.Principal) {
	t.Helper()

	auth := service.NewAuthService(repository.NewAuthRepository(tx))

	token, err := auth.PrepareSetup(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	session, _, err := auth.Setup(t.Context(), token, "admin", "Campfire-Dev-Password1!", "admin@example.test")
	if err != nil {
		t.Fatal(err)
	}

	return auth, service.PrincipalFromSession(session)
}

func TestFreshWorldSeedsVolumesWithoutSimulatorTables(t *testing.T) {
	for _, world := range []string{"browser", "developer"} {
		t.Run(world, func(t *testing.T) {
			ctx := t.Context()
			db, dir := legacyDB(t)
			tx := db.ORM().Session(&gorm.Session{Logger: freshWorldSQL{logger.Discard, t}})
			freshWorldAuth(t, tx)

			r, err := Open(ctx, tx, Options{Directory: dir, DeveloperWorld: world == "developer"})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()

			if world == "developer" {
				if err := r.SeedDeveloperWorld(ctx); err != nil {
					t.Fatal(err)
				}

				archive := fileOn(t, r, "mock-europe", model.FileOperationBackupRead, model.FileRequest{ServerID: "creative", Path: "savedata-mock-nightly.tar.gz"})

				m, err := backuparchive.Inspect(ctx, bytes.NewReader(archive.Data))
				if err != nil || m.Mode != model.BackupModeSavedata || m.Definition == nil {
					t.Fatalf("creative backup lost portable save-data definition: %s, %v", m.Mode, err)
				}
			} else {
				at := time.Unix(1700000000, 0).UTC()

				fixtures, err := devfixture.Seed(ctx, tx, at)
				if err != nil {
					t.Fatal(err)
				}

				if err := r.SeedInventory(ctx, fixtures, at); err != nil {
					t.Fatal(err)
				}
			}

			level := fileOn(t, r, "mock-europe", model.FileOperationReadChunk, model.FileRequest{ServerID: "survival", Path: "world/level.dat"})
			if string(level.Data) != devfixture.Files()["world/level.dat"] {
				t.Fatalf("seeded world data corrupted: %x", level.Data)
			}
		})
	}
}

func TestInteractiveExampleRuntime(t *testing.T) {
	db, dir := legacyDB(t)
	auth, admin := freshWorldAuth(t, db.ORM())
	ctx := service.WithActor(t.Context(), admin)

	r, err := Open(ctx, db.ORM(), Options{Directory: dir, DeveloperWorld: true, InstallInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(r.Close)

	if err := r.SeedDeveloperWorld(ctx); err != nil {
		t.Fatal(err)
	}

	panel := app.New(db, auth, app.Options{Runtime: r, StateDir: dir}).Deployment

	t.Run("EmberUpdateReady", func(t *testing.T) {
		var server database.Server
		if err := db.ORM().Where("name = ?", mockUpdateServerName).Take(&server).Error; err != nil {
			t.Fatal(err)
		}

		awaitGameReadiness(t, r, server.SparkID, server.ID)
	})

	t.Run("FirstSyncInstallSavedataBackup", func(t *testing.T) {
		if _, err := panel.Console(ctx, syncExampleID, "mock-config resume", false); err != nil {
			t.Fatal(err)
		}

		if _, err := panel.Action(ctx, firstSyncExampleID, model.ServerActionInstall); err != nil {
			t.Fatal(err)
		}

		awaitSuccess(t, r, configurationSparkID, firstSyncExampleID)

		if _, err := panel.Backup(ctx, firstSyncExampleID, model.BackupModeSavedata); err != nil {
			t.Fatal(err)
		}

		awaitSuccess(t, r, configurationSparkID, firstSyncExampleID)
	})

	t.Run("RestartExampleCleanReinstallSavedataBackup", func(t *testing.T) {
		if _, err := panel.Action(ctx, restartExampleID, model.ServerActionStop); err != nil {
			t.Fatal(err)
		}

		awaitSuccess(t, r, "mock-europe", restartExampleID)

		if _, err := panel.Reinstall(ctx, restartExampleID, model.ReinstallClean); err != nil {
			t.Fatal(err)
		}

		awaitSuccess(t, r, "mock-europe", restartExampleID)

		if _, err := panel.Backup(ctx, restartExampleID, model.BackupModeSavedata); err != nil {
			t.Fatal(err)
		}

		awaitSuccess(t, r, "mock-europe", restartExampleID)
	})
}
