package app_test

import (
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/campfire/app"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
)

func TestPanelCanReadExistingArchiveBeforeServingHTTP(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(state, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	const content = "saved archive bytes"

	row := database.Backup{ID: "previous", Name: "world.tar.gz", LocalStore: "panel", LocalKey: "previous.tar.gz", Local: true, Size: int64(len(content))}
	if err := repository.NewBackupRepository(db.ORM()).SaveArchive(ctx, row); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(state, "backups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, row.LocalKey), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))
	panel := app.New(db, auth, app.Options{StateDir: state})

	result, err := panel.Deployment.Backups.ReadArchive(ctx, row.ID, 0)
	if err != nil || string(result.Data) != content {
		t.Fatalf("read existing panel archive: got %q, err %v", result.Data, err)
	}
}
