package fileops

import (
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/shared/model"
)

func TestCopyFilesAndFolders(t *testing.T) {
	volume := t.TempDir()

	m := New(Host{FileOwner: func(*os.File, string) error { return nil }})
	defer m.Close()

	if err := os.Mkdir(filepath.Join(volume, "world"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(volume, "world", "save"), []byte("original"), 0750); err != nil {
		t.Fatal(err)
	}

	copyPath := func(src, dst string) error {
		_, err := m.Files(t.Context(), model.Deployment{ServerID: "server"}, volume, &State{}, model.FileRequest{ServerID: "server", Operation: model.FileOperationCopy, Path: src, Destination: dst})
		return err
	}
	for _, pair := range [][2]string{{"world", "backup"}, {"world/save", "save-copy"}} {
		if err := copyPath(pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(volume, "save-copy"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink("world", filepath.Join(volume, "link")); err != nil {
		t.Fatal(err)
	}

	for _, pair := range [][2]string{{"world", "backup"}, {"world/save", "save-copy"}, {"world", "world/sub"}, {"link/save", "bad"}, {"world/save", "link/bad"}} {
		if err := copyPath(pair[0], pair[1]); err == nil {
			t.Fatalf("unexpected success: %v", pair)
		}
	}

	for _, name := range []string{"world/save", "backup/save"} {
		b, err := os.ReadFile(filepath.Join(volume, name))
		if err != nil || string(b) != "original" {
			t.Fatalf("%s: %q, %v", name, b, err)
		}
	}
}
