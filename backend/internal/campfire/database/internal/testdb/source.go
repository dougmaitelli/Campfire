// Package testdb provides isolated database sources for migration and repository tests.
package testdb

import (
	"context"
	"crypto/rand"
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

// Source returns a temporary SQLite path or a PostgreSQL URL scoped to a new
// schema. Reuse it when reopening the same fixture.
func Source(t *testing.T, source string) string {
	t.Helper()

	if source == "" {
		return filepath.Join(t.TempDir(), "panel.db")
	}

	parsed, err := url.Parse(source)
	if err != nil || parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		t.Fatal("expected a PostgreSQL test URL")
	}

	admin, err := sql.Open("pgx", source)
	if err != nil {
		t.Fatal("invalid PostgreSQL test connection")
	}

	schema := "campfire_test_" + strings.ToLower(rand.Text())
	if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		_ = admin.Close()

		t.Fatal("could not create isolated PostgreSQL test schema")
	}

	t.Cleanup(func() {
		if _, err := admin.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("remove isolated test schema:", err)
		}

		_ = admin.Close()
	})

	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()

	return parsed.String()
}
