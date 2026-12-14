//go:build !production

package devspark

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"campfire/internal/campfire/database"
	"campfire/internal/devfixture"
	"campfire/internal/shared/utils"

	"gorm.io/gorm"
)

// A database and its node tree form one world. A mismatched or missing root
// must not silently regenerate fixtures over a user's edited game data.
type worldStorage struct {
	ID                 int `gorm:"primaryKey;autoIncrement:false"`
	Token              string
	Imported           bool
	PreservedInventory bool
}

const worldIDPrefix = ".campfire-world-"
const importStage = ".campfire-import"

// PreservedInventory reports whether this world was imported rather than
// bootstrapped. Callers must not add demonstration content to imported worlds.
func (r *Runtime) PreservedInventory() bool { return r.preservedInventory }

// The filesystem half of world publication is fsynced. SQLite WAL's normal
// setting need not flush a commit to disk until a later checkpoint. Make the
// matching SQL commit durable before publishing, without changing normal panel
// writes. synchronous is per connection and cannot be set inside a transaction.
func worldTransaction(db *gorm.DB, fn func(*gorm.DB) error) error {
	if db.Name() != "sqlite" {
		return database.Transaction(db, fn)
	}

	return db.Connection(func(conn *gorm.DB) (err error) {
		conn = conn.Session(&gorm.Session{NewDB: true})

		var previous int
		if err := conn.Raw("PRAGMA synchronous").Scan(&previous).Error; err != nil {
			return err
		}

		if previous < 2 { // FULL (2) and EXTRA (3) both synchronize WAL commits.
			if err := conn.Exec("PRAGMA synchronous = FULL").Error; err != nil {
				return err
			}

			defer func() {
				reset := conn.WithContext(context.WithoutCancel(conn.Statement.Context))
				err = errors.Join(err, reset.Exec(fmt.Sprintf("PRAGMA synchronous = %d", previous)).Error)
			}()
		}

		return database.Transaction(conn, fn)
	})
}

func (r *Runtime) openStorage(ctx context.Context) error {
	db := r.db.WithContext(ctx)

	var w worldStorage

	if err := worldTransaction(db, func(tx *gorm.DB) error {
		err := tx.Take(&w, "id = 1").Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		if w.ID != 0 {
			return checkWorldID(r.root, w.Token)
		}

		entries, err := os.ReadDir(r.root)
		if err != nil {
			return err
		}

		switch {
		case len(entries) == 0:
			w = worldStorage{ID: 1, Token: rand.Text()}
			if err := os.Mkdir(filepath.Join(r.root, worldIDPrefix+w.Token), 0700); err != nil {
				return err
			}
		case len(entries) == 1 && entries[0].IsDir() && strings.HasPrefix(entries[0].Name(), worldIDPrefix):
			// Crash after the atomic mkdir, before the first database commit.
			w = worldStorage{ID: 1, Token: strings.TrimPrefix(entries[0].Name(), worldIDPrefix)}
			if err := checkWorldID(r.root, w.Token); err != nil {
				return err
			}
		default:
			return errors.New("refusing to attach an unrecognized Spark directory to this database")
		}

		if err := syncDir(r.root); err != nil {
			return err
		}

		if err := syncDir(filepath.Dir(r.root)); err != nil {
			return err
		}

		return tx.Create(&w).Error
	}); err != nil {
		return err
	}

	r.preservedInventory = w.PreservedInventory
	if w.Imported {
		return publishNodes(r.root, w.Token)
	}

	if r.opts.DeveloperWorld {
		return nil // SeedDeveloperWorld checks the panel inventory after auth setup.
	}

	legacy, err := hasLegacyStorage(db)
	if err != nil || !legacy {
		return err
	}

	return r.materialize(ctx, nil)
}

func hasLegacyStorage(db *gorm.DB) (bool, error) {
	tables, err := db.Migrator().GetTables()
	if err != nil {
		return false, err
	}

	for _, table := range tables {
		switch table {
		case "runtime_records", "mock_backups", "mock_transfers", "transfer_deployments":
			return true, nil
		}
	}

	return false, nil
}

func hasInventoryRows(tx *gorm.DB, tables ...any) (bool, error) {
	for _, table := range tables {
		var rows []int
		if err := tx.Model(table).Select("1").Limit(1).Scan(&rows).Error; err != nil {
			return false, err
		}

		if len(rows) != 0 {
			return true, nil
		}
	}

	return false, nil
}

func checkWorldID(dir, token string) error {
	if len(token) < 26 || !utils.IsValidResourceID(token) {
		return errors.New("invalid Spark world identity")
	}

	info, err := os.Lstat(filepath.Join(dir, worldIDPrefix+token))
	if err != nil {
		return fmt.Errorf("cannot verify Spark storage identity: %w", err)
	}

	if !info.IsDir() {
		return errors.New("invalid Spark storage identity")
	}

	return nil
}

// Prepare the complete new filesystem out of view. Only commit the SQL
// checkpoints and retire the old tables after the staged tree is durable. A
// crash before commit regenerates staging; a crash after commit only renames it.
func (r *Runtime) materialize(ctx context.Context, seed func(*gorm.DB, string) (bool, error)) error {
	var w worldStorage

	err := worldTransaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := tx.Take(&w, "id = 1").Error; err != nil {
			return err
		}

		if w.Imported {
			return nil
		}

		if _, err := os.Lstat(filepath.Join(r.root, "nodes")); !errors.Is(err, fs.ErrNotExist) {
			if err != nil {
				return err
			}

			return errors.New("refusing to replace an existing Spark node tree")
		}

		stage := filepath.Join(r.root, importStage)
		if err := devfixture.RemoveWorldDirectory(stage); err != nil {
			return err
		}

		if err := os.Mkdir(stage, 0700); err != nil {
			return err
		}

		legacy, err := hasLegacyStorage(tx)
		if err != nil {
			return err
		}

		if legacy {
			// Complete old partial schemas before reading their inventory.
			tables := []any{&runtimeRecord{}, &backupRecord{}, &transferRecord{}, &transferDeployment{}}
			if err := tx.AutoMigrate(tables...); err != nil {
				return err
			}

			w.PreservedInventory = true
			// Older development builds created empty simulator tables before
			// bootstrapping. Their presence alone doesn't make an edited world.
			if r.opts.DeveloperWorld {
				if w.PreservedInventory, err = hasInventoryRows(tx, tables...); err != nil {
					return err
				}
			}

			if w.PreservedInventory {
				if err := importVolumes(ctx, tx, stage, r.opts.FileTime); err != nil {
					return err
				}
			}

			if err := tx.Migrator().DropTable(tables...); err != nil {
				return err
			}
		}

		if !w.PreservedInventory && seed != nil {
			if w.PreservedInventory, err = seed(tx, stage); err != nil {
				return err
			}
		}

		if err := os.Mkdir(filepath.Join(stage, worldIDPrefix+w.Token), 0700); err != nil {
			return err
		}

		if err := syncStaging(stage); err != nil {
			return err
		}

		if err := syncDir(r.root); err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		return tx.Model(&w).Updates(map[string]any{"imported": true, "preserved_inventory": w.PreservedInventory}).Error
	})
	if err != nil {
		return fmt.Errorf("materialize Spark world: %w", err)
	}

	if err := publishNodes(r.root, w.Token); err != nil {
		return err
	}

	r.preservedInventory = w.PreservedInventory

	return r.loadSparkRegistrations(ctx)
}

func publishNodes(root, token string) error {
	target, stage := filepath.Join(root, "nodes"), filepath.Join(root, importStage)
	if info, err := os.Lstat(target); err == nil {
		if !info.IsDir() {
			return errors.New("invalid Spark node directory")
		}

		return checkWorldID(target, token)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	info, err := os.Lstat(stage)
	if err != nil {
		return fmt.Errorf("missing committed Spark node tree: %w", err)
	}

	if !info.IsDir() {
		return errors.New("invalid staged Spark nodes")
	}

	if err := checkWorldID(stage, token); err != nil {
		return err
	}

	if err := os.Rename(stage, target); err != nil {
		return err
	}

	return syncDir(root)
}

func syncDir(name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}

	return errors.Join(f.Sync(), f.Close())
}

func syncStaging(stage string) error {
	return filepath.WalkDir(stage, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Game trees have already synchronized their files and directories before
		// applying possibly restrictive user permissions.
		if d.IsDir() && d.Name() == "data" && filepath.Base(filepath.Dir(filepath.Dir(name))) == "runtime" {
			return filepath.SkipDir
		}

		if d.IsDir() || d.Type().IsRegular() {
			return syncDir(name)
		}

		return fmt.Errorf("unexpected special file in Spark storage: %s", name)
	})
}
