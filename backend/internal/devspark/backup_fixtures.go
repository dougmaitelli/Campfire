//go:build !production

package devspark

import (
	"context"
	"strings"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func (inv fixtureInventory) seedBackupModes(ctx context.Context, tx *gorm.DB, at time.Time) error {
	ember, err := repository.NewEmberRepository(tx).Get(ctx, devfixture.CurrentMinecraftEmberID)
	if err != nil {
		return err
	}

	servers := repository.NewServerRepository(tx)

	server, err := servers.Get(ctx, "creative")
	if err != nil {
		return err
	}

	server.EmberID, server.StartupCommand = ember.ID, "Standard"
	server.ServerConfiguration = ember.ProposedServerConfiguration(server.ServerConfiguration)

	deployment, err := model.NewDeployment(server.ID, server.ServerConfiguration, ember)
	if err != nil {
		return err
	}

	server.EmberHash = model.DeploymentHash(deployment)
	if err := servers.Save(ctx, server, false); err != nil {
		return err
	}

	record := inv.volumes[server.ID]
	record.Deployment = storedDeployment(deployment)

	for _, entry := range devfixture.Backups(at) {
		mode := model.BackupModeFull
		if entry.Name == "mock-nightly.tar.gz" {
			mode = model.BackupModeSavedata
		}

		options := model.BackupOptions{Mode: mode, EmberRevision: model.EmberHash(ember), Definition: model.NewBackupDefinition(server, ember)}
		if mode == model.BackupModeSavedata {
			options.Paths = ember.SavedataPaths
		}

		entry.Name = mode.ArchiveName(strings.TrimSuffix(entry.Name, ".tar.gz"))
		if err := inv.seedBackupArchive(ctx, tx, record, entry, options); err != nil {
			return err
		}
	}

	return repository.NewBackupRepository(tx).SavePolicy(ctx, server.ID, model.BackupPolicy{Storage: model.BackupStorageLocal, LocalKeepLast: 3, LocalMaxAgeDays: 30, Savedata: model.BackupRetention{LocalKeepLast: 12, LocalMaxAgeDays: 7}})
}
