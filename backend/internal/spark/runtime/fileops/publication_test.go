package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestPublicationRejectsRedirectedParent(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	if err := root.MkdirAll("other/nested", 0700); err != nil {
		t.Fatal(err)
	}

	if err := root.WriteFile("source", []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}

	// A parent checked during preflight may have become an in-volume link.
	if err := root.Symlink("other", "parent"); err != nil {
		t.Fatal(err)
	}

	if err := RenameNoReplace(root, "source", "parent/nested/result"); err == nil {
		t.Fatal("published through a symlink")
	}

	if _, err := root.Lstat("other/nested/result"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("changed the redirected destination", err)
	}

	if data, err := root.ReadFile("source"); err != nil || string(data) != "saved" {
		t.Fatal("lost the source", string(data), err)
	}
}

func TestSharedPublicationRejectsNonregularStages(t *testing.T) {
	for _, kind := range []string{"directory", "symlink", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()

			if err := os.WriteFile(filepath.Join(root.Name(), "target.txt"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}

			switch kind {
			case "directory":
				err = root.Mkdir("staged", 0700)
			case "symlink":
				err = root.Symlink("target.txt", "staged")
			case "fifo":
				err = syscall.Mkfifo(filepath.Join(root.Name(), "staged"), 0600)
			}

			if err != nil {
				t.Fatal(err)
			}

			info, err := root.Stat("target.txt")
			if err != nil {
				t.Fatal(err)
			}

			if err := PublishStagedFile(t.Context(), root, "staged", "target.txt", StatRevision(info)); err == nil {
				t.Fatal("published a nonregular staged entry")
			}

			data, err := root.ReadFile("target.txt")
			if err != nil || string(data) != "original" {
				t.Fatal("changed destination", string(data), err)
			}
		})
	}
}

func TestDestinationRevisionDetectsSameSizeReplacementWithRestoredMtime(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	for name, data := range map[string]string{"staged": "new", "target.txt": "old"} {
		if err := os.WriteFile(filepath.Join(root.Name(), name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}

	before, err := root.Stat("target.txt")
	if err != nil {
		t.Fatal(err)
	}

	if err := root.Remove("target.txt"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root.Name(), "target.txt"), []byte("own"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chtimes(filepath.Join(root.Name(), "target.txt"), before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}

	if err := PublishStagedFile(t.Context(), root, "staged", "target.txt", StatRevision(before)); err == nil {
		t.Fatal("replaced a different inode with the same size and mtime")
	}

	data, err := root.ReadFile("target.txt")
	if err != nil || string(data) != "own" {
		t.Fatal("replaced concurrent content", string(data), err)
	}
}
