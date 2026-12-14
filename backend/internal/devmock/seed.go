//go:build !production

package devmock

import (
	"context"
	"path/filepath"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	"campfire/internal/devspark"

	"gorm.io/gorm"
)

// Username and Password are the interactive development runner's initial credentials.
const (
	Username = "admin"
	Password = "Campfire-Dev-Password1!"
)

func openWorld(ctx context.Context, db *gorm.DB, auth *service.AuthService, world *devfixture.DirectoryLease) (_ *devspark.Runtime, err error) {
	r, err := devspark.Open(ctx, db, devspark.Options{
		Directory:      filepath.Join(world.Path(), "sparks"),
		WorldLease:     world,
		DeveloperWorld: true,
		PowerInterval:  5 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			r.Close()
		}
	}()

	token, err := auth.PrepareSetup(ctx)
	if err != nil {
		return nil, err
	}

	if token != "" {
		if _, _, err := auth.Setup(ctx, token, Username, Password, "admin@example.test"); err != nil {
			return nil, err
		}
	}

	if err := r.SeedDeveloperWorld(ctx); err != nil {
		return nil, err
	}

	if r.PreservedInventory() {
		return r, nil
	}

	if err := database.Transaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		const observerSeedMarkerID = 6

		var count int64
		if err := tx.Model(&devfixture.SeedMarker{}).Where("id = ?", observerSeedMarkerID).Count(&count).Error; err != nil || count != 0 {
			return err
		}

		if err := devfixture.SeedObserver(ctx, tx, time.Now().UTC()); err != nil {
			return err
		}

		return tx.Create(&devfixture.SeedMarker{ID: observerSeedMarkerID}).Error
	}); err != nil {
		return nil, err
	}

	for _, seed := range []func(context.Context, *gorm.DB) error{seedCrashFixtures, seedAvailabilityFixtures, seedSessionFixtures, seedHistoryExamples} {
		if err := seed(ctx, db); err != nil {
			return nil, err
		}
	}

	return r, nil
}
