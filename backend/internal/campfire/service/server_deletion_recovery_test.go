package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

type lostDeleteResponse struct{ *backupTestRouter }

func (r lostDeleteResponse) Action(ctx context.Context, spark string, request model.RuntimeRequest) (model.RuntimeStatus, error) {
	status, err := r.backupTestRouter.Action(ctx, spark, request)
	if err == nil && request.Action == model.ServerActionDelete {
		return model.RuntimeStatus{}, errors.New("delete response lost")
	}

	return status, err
}

func TestDeleteClearsRuntimeAndDeliveryCaches(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Lifecycle

	id := f.server.ID
	if _, ok := d.statuses[id]; !ok || d.delivered[id] == "" {
		t.Fatal("installed server missing from caches")
	}

	if err := d.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}

	if _, ok := d.statuses[id]; ok {
		t.Error("deleted server retained runtime status")
	}

	if _, ok := d.delivered[id]; ok {
		t.Error("deleted server retained delivery revision")
	}
}

func TestDeleteWithoutSavedConfigurationPreservesOrphanedData(t *testing.T) {
	f, backups, _, router := backupFixture(t)
	// Simulate a Spark that lost its saved configuration after acknowledging it.
	if err := os.Remove(filepath.Join(router.stores[f.server.SparkID].Directory, f.server.SparkID, f.server.ID+".json")); err != nil {
		t.Fatal(err)
	}

	if err := backups.Lifecycle.Delete(t.Context(), f.server.ID); err == nil {
		t.Fatal("expected orphaned data to prevent deletion")
	}

	pending, err := repository.NewServerRepository(f.db.ORM()).DeletionPending(t.Context(), f.server.ID)
	if err != nil || !pending {
		t.Fatal("lost deletion intent or released reservation", pending, err)
	}

	if _, err := os.Stat(filepath.Join(f.source.Directory, f.server.ID, "data", "world.bin")); err != nil {
		t.Fatal("deleted orphaned game data", err)
	}
}

func TestPendingServerDeletionFencesRetentionAcrossFailureAndRestart(t *testing.T) {
	for _, failure := range []string{"database", "lost-response"} {
		t.Run(failure, func(t *testing.T) {
			f, backups, remote, router := backupFixture(t)
			seedBackup(t, f, "old", time.Now().Add(-2*time.Hour))
			seedBackup(t, f, "new", time.Now())

			policy := model.BackupPolicy{Storage: model.BackupStorageS3}
			if err := backups.SavePolicy(t.Context(), f.server.ID, policy); err != nil {
				t.Fatal(err)
			}

			if err := backups.reconcile(t.Context(), f.server.ID); err != nil {
				t.Fatal(err)
			}

			policy.LocalKeepLast, policy.RemoteKeepLast = 1, 1
			if err := backups.SavePolicy(t.Context(), f.server.ID, policy); err != nil {
				t.Fatal(err)
			}

			if failure == "database" {
				if err := f.db.ORM().Callback().Delete().Before("gorm:delete").Register("fail-server-delete", func(tx *gorm.DB) {
					if tx.Statement.Table == "servers" {
						_ = tx.AddError(errors.New("database deletion failed"))
					}
				}); err != nil {
					t.Fatal(err)
				}
			} else {
				backups.Lifecycle.Remote = lostDeleteResponse{router}
			}

			if err := backups.Lifecycle.Delete(t.Context(), f.server.ID); err == nil {
				t.Fatal("expected deletion failure")
			}

			var server database.Server
			if err := f.db.ORM().Where("id = ?", f.server.ID).Take(&server).Error; err != nil || !server.DeletionPending {
				t.Fatal("deletion intent was not durable", server, err)
			}
			// Fresh service instances have no old lifecycle/backup locks or caches.
			original := backups.Lifecycle
			restarted := &ServerLifecycleService{DeploymentService: DeploymentService{Servers: NewServerService(repository.NewServerRepository(f.db.ORM()), original.Embers), Sparks: original.Sparks, Embers: original.Embers, Remote: router}}

			backups = NewBackupService(repository.NewBackupRepository(f.db.ORM()), restarted, remote)

			restarted.Backups = backups
			if err := backups.reconcile(t.Context(), f.server.ID); !errors.Is(err, repository.ErrServerDeleting) {
				t.Fatal("retention did not honor pending deletion", err)
			}

			if _, err := restarted.Action(t.Context(), f.server.ID, model.ServerActionStart); !errors.Is(err, repository.ErrServerDeleting) {
				t.Fatal("allowed mutation while deletion pending", err)
			}

			old := filepath.Join(f.source.Directory, f.server.ID, "backups", "old.tar.gz")
			if _, err := os.Stat(old); err != nil || len(remote.objects) != 2 {
				t.Fatal("pending deletion lost recovery copies", err, len(remote.objects))
			}

			if failure == "database" {
				if err := f.db.ORM().Callback().Delete().Remove("fail-server-delete"); err != nil {
					t.Fatal(err)
				}
			}

			deadline := time.Now().Add(5 * time.Second)

			for {
				status, err := router.Action(t.Context(), f.server.SparkID, model.RuntimeRequest{ServerID: f.server.ID, Action: model.ServerActionStatus})
				if err != nil {
					t.Fatal(err)
				}

				if !status.Busy {
					break
				}

				if time.Now().After(deadline) {
					t.Fatal("runtime deletion did not finish")
				}

				time.Sleep(10 * time.Millisecond)
			}

			if err := restarted.Delete(t.Context(), f.server.ID); err != nil {
				t.Fatal("deletion retry failed", err)
			}

			catalog, err := backups.Catalog(t.Context(), Principal{Admin: true})
			if err != nil || len(catalog) != 2 || len(remote.objects) != 2 {
				t.Fatal(catalog, err)
			}

			for _, archive := range catalog {
				if archive.ServerID != "" || !archive.Local || !archive.Remote {
					t.Fatal("retry did not preserve independent copies", archive)
				}
			}

			if _, err := os.Stat(old); err != nil {
				t.Fatal(err)
			}
		})
	}
}
