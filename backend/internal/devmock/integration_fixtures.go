//go:build !production

package devmock

import (
	"campfire/internal/devfixture"
	"context"

	"gorm.io/gorm"

	"campfire/internal/devmock/integrations"
)

const integrationSeedMarkerID = 13

// EnableIntegrationExample connects Discord once per disposable mock session.
// Removing or disabling it in the UI survives watcher-triggered rebuilds.
func seedIntegrationExample(ctx context.Context, db *gorm.DB, provider *integrations.Discord, secretsDirectory string) error {
	var count int64
	if err := db.WithContext(ctx).Model(&devfixture.SeedMarker{}).Where("id = ?", integrationSeedMarkerID).Count(&count).Error; err != nil || count > 0 {
		return err
	}

	if err := provider.Seed(ctx, db, secretsDirectory); err != nil {
		return err
	}

	return db.WithContext(ctx).Create(&devfixture.SeedMarker{ID: integrationSeedMarkerID}).Error
}
