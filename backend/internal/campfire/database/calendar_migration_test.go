package database_test

import (
	"path/filepath"
	"testing"

	"campfire/internal/campfire/database"
)

func TestCalendarMigrationKeepsExistingArchivesUnderServerLimits(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "calendar.db")

	db, err := database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}

	archive := database.Backup{Name: "old.tar.gz", Key: "archive", Pinned: true}
	if err := db.ORM().Create(&archive).Error; err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{"DROP INDEX uidx_schedules_initial_server_id", "ALTER TABLE schedules DROP COLUMN initial_server_id", "ALTER TABLE backup_policies DROP COLUMN local_preset", "ALTER TABLE backup_policies DROP COLUMN remote_preset", "ALTER TABLE backup_policies DROP COLUMN savedata_local_preset", "ALTER TABLE backup_policies DROP COLUMN savedata_remote_preset", "UPDATE schema_migrations SET version=13"} {
		if err := db.ORM().Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	var stored database.Backup
	if err := db.ORM().Take(&stored, "id = ?", archive.ID).Error; err != nil || !stored.Pinned {
		t.Fatalf("archive after migration: %+v %v", stored, err)
	}

	if !db.ORM().Migrator().HasIndex(&database.Schedule{}, "InitialServerID") {
		t.Fatal("missing unique setup index")
	}
}
