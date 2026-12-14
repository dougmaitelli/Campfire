//go:build !production

package devspark

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/campfire/database"

	"gorm.io/gorm"
)

func TestWorldPublicationSurvivesInterruptedImport(t *testing.T) {
	ctx := t.Context()
	db, dir := legacyDB(t)
	opts := Options{Directory: dir, DeveloperWorld: true}

	if err := db.ORM().Exec("PRAGMA synchronous = NORMAL").Error; err != nil {
		t.Fatal(err)
	}

	r, err := Open(ctx, db.ORM(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	interrupted := errors.New("interrupted before commit")

	for _, value := range []string{"discard", "keep"} {
		err := r.materialize(ctx, func(tx *gorm.DB, stage string) (bool, error) {
			var syncLevel int
			if err := tx.Raw("PRAGMA synchronous").Scan(&syncLevel).Error; err != nil {
				return false, err
			}

			if syncLevel < 2 {
				return false, fmt.Errorf("publication transaction can lose its commit: synchronous=%d", syncLevel)
			}

			if err := tx.Create(&database.Spark{ID: value, Name: value}).Error; err != nil {
				return false, err
			}

			node := filepath.Join(stage, value)
			if err := os.Mkdir(node, 0700); err != nil {
				return false, err
			}

			if err := os.WriteFile(filepath.Join(node, "marker"), []byte(value), 0600); err != nil {
				return false, err
			}

			if value == "discard" {
				return false, interrupted
			}

			return false, nil
		})
		if value == "discard" && !errors.Is(err, interrupted) || value == "keep" && err != nil {
			t.Fatal(value, err)
		}

		var panelSync int
		if err := db.ORM().Raw("PRAGMA synchronous").Scan(&panelSync).Error; err != nil || panelSync != 1 {
			t.Fatalf("publication changed the panel's WAL settings: %d, %v", panelSync, err)
		}
	}

	r.Close()

	// Recreate the crash boundary after the durable SQL commit but before
	// the staging rename. Reopen must publish that exact committed tree.
	if err := os.Rename(filepath.Join(dir, "nodes"), filepath.Join(dir, importStage)); err != nil {
		t.Fatal(err)
	}

	next, err := Open(ctx, db.ORM(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()

	if !next.Connected("keep") || next.Connected("discard") {
		t.Fatal("recovered SQL inventory does not match the successful import")
	}

	if data, err := os.ReadFile(filepath.Join(dir, "nodes", "keep", "marker")); err != nil || string(data) != "keep" {
		t.Fatalf("committed node data missing: %q, %v", data, err)
	}

	if _, err := os.Stat(filepath.Join(dir, "nodes", "discard")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uncommitted node data survived: %v", err)
	}
}
