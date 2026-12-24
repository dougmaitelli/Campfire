package repository_test

import (
	"os"
	"testing"

	"campfire/internal/campfire/database/internal/testdb"
)

func testDatabaseSource(t *testing.T) string {
	t.Helper()

	return testdb.Source(t, os.Getenv("CAMPFIRE_TEST_POSTGRES"))
}
