package database_test

import (
	"campfire/internal/campfire/database"
	"path/filepath"
	"testing"
)

func TestLanguageMigrationPreservesLiteralNotifications(t *testing.T) {
	path := filepath.Join(t.TempDir(), "language.db")

	db, err := database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	item := database.Notification{Title: "Old title", Body: "Operator text"}
	if err := db.ORM().Create(&item).Error; err != nil {
		t.Fatal(err)
	}

	for _, sql := range []string{"ALTER TABLE users DROP COLUMN language", "ALTER TABLE notifications DROP COLUMN message", "UPDATE schema_migrations SET version=14"} {
		if err := db.ORM().Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	var stored database.Notification
	if err := db.ORM().Take(&stored, item.ID).Error; err != nil {
		t.Fatal(err)
	}

	title, body := stored.Message.Render("pt", stored.Title, stored.Body)
	if stored.Message != nil || title != item.Title || body != item.Body {
		t.Fatal(stored)
	}
}
