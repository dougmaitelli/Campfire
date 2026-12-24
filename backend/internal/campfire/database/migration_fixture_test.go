package database_test

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/internal/testdb"
)

// migrationFixture isolates destructive legacy schemas, including each version subtest.
func migrationFixture(t *testing.T) (string, *database.Database) {
	t.Helper()

	configured := os.Getenv("CAMPFIRE_TEST_POSTGRES")
	if configured == "" {
		// Retain support for the older migration-only setting, with the same isolation.
		configured = os.Getenv("CAMPFIRE_TEST_MIGRATION_POSTGRES")
	}

	source := testdb.Source(t, configured)

	db, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if configured == "" {
		return source, db
	}

	if db.ORM().Name() != "postgres" {
		t.Fatal("expected a PostgreSQL migration fixture")
	}

	var schema string
	if err := db.ORM().Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}

	fixture, err := url.Parse(source)
	if err != nil || !strings.HasPrefix(schema, "campfire_test_") || schema != fixture.Query().Get("search_path") {
		t.Fatal("migration fixture is not in an isolated PostgreSQL schema")
	}

	t.Log("PostgreSQL migration schema:", schema)

	return source, db
}
