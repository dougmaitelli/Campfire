//go:build !production

package devmock

import (
	"path/filepath"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
)

func TestSimulatedFileChunkHonorsRequestedCount(t *testing.T) {
	ctx := t.Context()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "mock.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	r := &Runtime{db: db.ORM()}
	if err := r.db.AutoMigrate(&runtimeRecord{}); err != nil {
		t.Fatal(err)
	}

	if err := r.db.Create(&runtimeRecord{ServerID: "game", SparkID: "node", Files: map[string]string{"world": "abcdef"}}).Error; err != nil {
		t.Fatal(err)
	}

	chunk, err := r.Files(ctx, "node", model.FileRequest{ServerID: "game", Operation: model.FileOperationReadChunk, Path: "world", Revision: revision("abcdef"), Offset: 2, Size: 2})
	if err != nil || string(chunk.Data) != "cd" {
		t.Fatalf("partial read: got %q, %v; want cd", chunk.Data, err)
	}
}
