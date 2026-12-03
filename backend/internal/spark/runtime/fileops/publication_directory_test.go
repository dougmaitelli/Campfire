package fileops

import (
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/shared/model"
)

func fileOperation(t *testing.T, m *Manager, volume string, op model.FileOperation, src, dst string) {
	t.Helper()

	_, err := m.Files(t.Context(), model.Deployment{ServerID: "server"}, volume, &State{}, model.FileRequest{ServerID: "server", Operation: op, Path: src, Destination: dst})
	if err != nil {
		t.Fatal(op, err)
	}
}

func TestSetgidGameVolumeAllowsPrivateBuilds(t *testing.T) {
	volume := t.TempDir()
	if err := os.Chmod(volume, os.ModeSetgid|0770); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(volume, "source"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	m := New(Host{FileOwner: func(*os.File, string) error { return nil }})
	defer m.Close()

	fileOperation(t, m, volume, model.FileOperationCopy, "source", "copy")
	fileOperation(t, m, volume, model.FileOperationCompress, "source", "save.zip")

	entries, err := os.ReadDir(volume)
	if err != nil || len(entries) != 3 {
		t.Fatal("unexpected files after publication", entries, err)
	}
}

func TestFreshExtractionKeepsPinnedDestinationAfterRename(t *testing.T) {
	volume := t.TempDir()

	name := func(s string) string { return filepath.Join(volume, s) }
	if err := os.WriteFile(name("source"), []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}

	swap := false

	m := New(Host{FileOwner: func(f *os.File, _ string) error {
		if !swap {
			return nil
		}

		swap = false

		if err := os.Rename(name("fresh"), name("moved")); err != nil {
			return err
		}

		if err := os.Mkdir(name("fresh"), 0700); err != nil {
			return err
		}

		return f.Chmod(0750)
	}})
	defer m.Close()

	fileOperation(t, m, volume, model.FileOperationCompress, "source", "save.zip")

	swap = true

	fileOperation(t, m, volume, model.FileOperationExtract, "save.zip", "fresh")

	info, err := os.Stat(name("fresh"))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("replacement metadata changed", info, err)
	}

	entries, err := os.ReadDir(name("fresh"))
	if err != nil || len(entries) != 0 {
		t.Fatal("replacement contents changed", entries, err)
	}

	data, err := os.ReadFile(name("moved/source"))
	if err != nil || string(data) != "saved" {
		t.Fatal("wrong extraction destination", string(data), err)
	}
}
