package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDarwinTraversalRejectsMountAndParentEscape(t *testing.T) {
	root, err := os.Open("/")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	// devfs is a real nested mount on macOS. Check intermediate components
	// too, without requiring mount privileges or modifying any host files.
	for _, name := range []string{"dev", "dev/.", "../", "/"} {
		fd, err := openWithinMount(int(root.Fd()), name, unix.O_DIRECTORY)
		if err == nil {
			_ = unix.Close(fd)
		}

		if !errors.Is(err, unix.EXDEV) {
			t.Errorf("traversal of %q: want mount or containment error, got %v", name, err)
		}
	}
}

func TestDarwinPinnedReadRejectsReplacement(t *testing.T) {
	volume := t.TempDir()

	dir, err := os.Open(volume)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = dir.Close() }()

	name := filepath.Join(volume, "save")
	if err := os.WriteFile(name, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}

	pin, err := openPinnedNode(dir, "save", pinFlags)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pin.Close() }()

	if err := os.Rename(name, name+".old"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(name, []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}

	file, err := reopenPinned(int(dir.Fd()), "save", int(pin.Fd()))
	if file != nil {
		_ = file.Close()
	}

	if !errors.Is(err, unix.ESTALE) {
		t.Fatalf("reopened a different file: %v", err)
	}
}
