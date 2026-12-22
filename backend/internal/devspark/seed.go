//go:build !production

// Package devspark implements the non-production Spark transport used by the
// interactive panel and disposable browser runs. The caller owns the database.
package devspark

import (
	"context"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/devfixture"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

// Options configures the isolated node directory and synthetic container inputs.
type Options struct {
	Directory       string                     // persistent for development; temporary for browser runs
	WorldLease      *devfixture.DirectoryLease // optional lease on Directory's parent held by the caller through runtime and DB shutdown
	DeveloperWorld  bool                       // choose import or first-boot fixtures after panel setup
	Now             func() time.Time
	FileTime        time.Time
	InstallLines    []string
	InstallInterval time.Duration
	PowerInterval   time.Duration
	InstalledFiles  func(model.RuntimeConfiguration) map[string]string
	StartLogs       func(model.RuntimeConfiguration) string
	OnRunningSample func(context.Context, string, string) error
}

// Open attaches the database to its private node tree and recovers interrupted
// publication. It never creates accounts, servers, or examples.
func Open(ctx context.Context, db *gorm.DB, opts Options) (_ *Runtime, err error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	if opts.FileTime.IsZero() {
		opts.FileTime = time.Unix(1700000000, 0).UTC()
	}

	if len(opts.InstallLines) == 0 {
		opts.InstallLines = []string{"Preparing the server directory", "Installing server files", "Installation complete"}
	}

	if opts.InstallInterval <= 0 {
		opts.InstallInterval = 500 * time.Millisecond
	}

	r, err := newRuntime(ctx, db, opts)
	if err != nil {
		return nil, err
	}

	defer func() {
		if err != nil {
			r.Close()
		}
	}()

	if err := db.WithContext(ctx).AutoMigrate(&devfixture.SeedMarker{}, &worldStorage{}, &sparkClientRecord{}); err != nil {
		return nil, err
	}

	if err := r.openStorage(ctx); err != nil {
		return nil, err
	}

	if err := r.loadSparkRegistrations(ctx); err != nil {
		return nil, err
	}

	return r, nil
}

// SeedInventory materializes the runtime side of a fresh devfixture world and
// its backup catalog. Reopening a published inventory leaves user edits intact.
func (r *Runtime) SeedInventory(ctx context.Context, fixtures []devfixture.Server, at time.Time) error {
	return r.materialize(ctx, func(tx *gorm.DB, stage string) (bool, error) {
		inv := fixtureInventory{stage: stage, volumes: make(map[string]*runtimeRecord, len(fixtures))}
		if err := inv.seedInventory(ctx, tx, fixtures, at, false); err != nil {
			return false, err
		}

		return false, inv.publish(ctx, r.opts.FileTime)
	})
}

// Developer scenarios refine the same deployments before their volumes are written.
// Archives capture their fixture's contents at the point the backup is seeded.
type fixtureInventory struct {
	stage   string
	volumes map[string]*runtimeRecord
}

func (inv fixtureInventory) publish(ctx context.Context, at time.Time) error {
	for _, record := range inv.volumes {
		if err := publishVolume(ctx, inv.stage, *record, at, fixturePermissions); err != nil {
			return err
		}
	}

	return nil
}

func (inv fixtureInventory) seedInventory(ctx context.Context, tx *gorm.DB, fixtures []devfixture.Server, at time.Time, developer bool) error {
	if err := seedSparkClients(ctx, tx); err != nil {
		return err
	}

	for i, fixture := range fixtures {
		ember, err := repository.NewEmberRepository(tx).Get(ctx, fixture.EmberID)
		if err != nil {
			return err
		}

		deployment, err := model.NewDeployment(fixture.ID, fixture.ServerConfiguration, ember)
		if err != nil {
			return err
		}

		record := newRecord(fixture.SparkID, deployment)

		record.State = fixture.State
		if developer && fixture.ID == "modded" {
			record.State = model.RuntimeStateNotInstalled
		}

		if record.State != model.RuntimeStateNotInstalled {
			if developer {
				record.Files = mockFiles()
			} else {
				record.Files = devfixture.Files()
			}

			record.Logs = devfixture.ConsoleLogs

			record.StartedAt = at.Add(-time.Duration(i+1) * limits.Day).Unix()
			if fixture.State == model.RuntimeStateStopped {
				record.StoppedAt = at.Add(-2 * time.Hour).Unix()
			}
		}

		inv.volumes[record.ServerID] = &record

		// Creative's interactive archives use the portable Ember configured below.
		if record.Files == nil || developer && fixture.ID == "creative" {
			continue
		}

		for _, entry := range devfixture.Backups(at) {
			if err := inv.seedBackupArchive(ctx, tx, &record, entry, model.BackupOptions{}); err != nil {
				return err
			}
		}
	}

	return nil
}

// SeedDeveloperWorld upgrades existing example databases without replacing
// inventory or re-inserting examples removed by the user. New installations
// start with exactly the same base inventory as a browser run.
func (r *Runtime) SeedDeveloperWorld(ctx context.Context) error {
	return r.materialize(ctx, func(tx *gorm.DB, stage string) (bool, error) {
		// Even an entirely deleted fleet can retain its original seed marker.
		// Never rerun historical content upgrades against a user's inventory.
		preserved, err := hasInventoryRows(tx, &devfixture.SeedMarker{}, &database.Spark{}, &database.Server{}, &database.Ember{}, &database.Plugin{})
		if err != nil || preserved {
			return preserved, err
		}

		inv := fixtureInventory{stage: stage, volumes: make(map[string]*runtimeRecord)}
		if err := inv.seedDeveloperFixtures(ctx, tx, r.now().UTC()); err != nil {
			return false, err
		}

		if err := r.seedPluginUpdates(ctx, tx); err != nil {
			return false, err
		}

		return false, inv.publish(ctx, r.opts.FileTime)
	})
}

func (inv fixtureInventory) seedDeveloperFixtures(ctx context.Context, tx *gorm.DB, at time.Time) error {
	fixtures, err := devfixture.Seed(ctx, tx, at)
	if err != nil {
		return err
	}

	if err := inv.seedInventory(ctx, tx, fixtures, at, true); err != nil {
		return err
	}

	for _, seed := range []func(context.Context, *gorm.DB) error{seedEmberUpdates, inv.seedServerEmberUpdate,
		func(ctx context.Context, tx *gorm.DB) error { return inv.seedBackupModes(ctx, tx, at) },
		inv.seedFixtureVariations, seedTransferHistory, inv.seedLogAlertFixture, inv.seedConfigurationScenarios, inv.seedSteamFixtures} {
		if err := seed(ctx, tx); err != nil {
			return err
		}
	}

	return nil
}
