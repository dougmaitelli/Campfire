package fileops

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/spark/runtime/fileops/gamepath"
)

func TestOldCopyStageCleanupRemovesOnlyVerifiedWork(t *testing.T) {
	volume := t.TempDir()

	root, err := os.OpenRoot(volume)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	old := time.Now().Add(-2 * time.Hour)

	abandoned, other := gamepath.BuildStagingPrefix+rand.Text(), gamepath.BuildStagingPrefix+rand.Text()
	for _, name := range []string{abandoned, other} {
		dir := filepath.Join(volume, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}

		child := name
		if name == other {
			child = "unrelated"
		}

		if err := os.WriteFile(filepath.Join(dir, child), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}

	m := New(Host{})
	defer m.Close()

	m.pruneUploads(root, &State{})

	if _, err := root.Stat(abandoned); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("abandoned copy not removed", err)
	}

	if data, err := root.ReadFile(filepath.Join(other, "unrelated")); err != nil || string(data) != "data" {
		t.Fatal("unrelated contents removed", err)
	}
}
