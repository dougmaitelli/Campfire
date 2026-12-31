package database_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"campfire/internal/campfire/database"
)

func TestEmberURLMigrationPreservesSourceSchemaAndUserKeys(t *testing.T) {
	source, db := migrationFixture(t)

	const legacy = `{"schema":1,"%s":"/logo.svg","%s":"https://example.org/game.json","images":{"artUrl":"alpine:3.22"},"origin":{"update_url":"https://example.org/egg"},"readiness":{"strip_ansi":true,"any":[{"value":"Ready"}]},"configs":[{"strings":true,"values":{"updateUrl":"literal"}}]}`

	spellings := [][2]string{{"artUrl", "updateUrl"}, {"ArtURL", "UPDATE_URL"}, {"ART_URL", "UpdateUrl"}}
	for i := range 35 {
		keys := spellings[i%len(spellings)]

		definition := fmt.Sprintf(legacy, keys[0], keys[1])
		if err := db.ORM().Exec("INSERT INTO embers (id, name, definition, created_at, update_checked_at, update_available) VALUES (?, ?, ?, ?, ?, ?)", fmt.Sprintf("game-%02d", i), "Game", definition, "2026-01-01", 123, true).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 37").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = upgraded.Close() })

	var definitions []string
	if err := upgraded.ORM().Table("embers").Where("update_checked_at = ? AND update_available = ?", 123, true).Pluck("definition", &definitions).Error; err != nil || len(definitions) != 35 {
		t.Fatal("lost Ember or update state", len(definitions), err)
	}

	for _, definition := range definitions {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(definition), &fields); err != nil {
			t.Fatal(err)
		}

		if fields["artUrl"] != nil || fields["updateUrl"] != nil || string(fields["art_url"]) != `"/logo.svg"` || string(fields["update_url"]) != `"https://example.org/game.json"` {
			t.Fatal("URLs not migrated", definition)
		}

		if string(fields["schema"]) != "1" || string(fields["images"]) != `{"artUrl":"alpine:3.22"}` || string(fields["origin"]) != `{"update_url":"https://example.org/egg"}` || string(fields["configs"]) != `[{"strings":true,"values":{"updateUrl":"literal"}}]` {
			t.Fatal("migration altered unrelated data", definition)
		}
	}

	var stored database.Ember
	if err := upgraded.ORM().First(&stored, "id = ?", "game-01").Error; err != nil {
		t.Fatal("historical fields prevented reading an upgraded Ember", err)
	}

	ember := stored.Definition
	if ember.ArtURL != "/logo.svg" || ember.UpdateURL != "https://example.org/game.json" || ember.Readiness == nil || len(ember.Readiness.Any) != 1 || ember.Readiness.Any[0].Value != "Ready" || len(ember.Configs) != 1 || ember.Configs[0].Values["updateUrl"] != "literal" {
		t.Fatal("lost stored URLs or runtime settings")
	}
}

func TestEmberURLMigrationRejectsConflicts(t *testing.T) {
	source, db := migrationFixture(t)

	const ambiguous = `{"ART_URL":"","artUrl":"/logo.svg"}`

	if err := db.ORM().Exec("INSERT INTO embers (id, name, definition, created_at) VALUES ('game', 'Game', ?, '2026-01-01')", ambiguous).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 37").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.Open(t.Context(), source)
	if err == nil {
		_ = reopened.Close()

		t.Fatal("migration silently discarded conflicting artwork")
	}

	if !strings.Contains(err.Error(), `duplicate definition key "art_url"`) {
		t.Fatal(err)
	}
}
