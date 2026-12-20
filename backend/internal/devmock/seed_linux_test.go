//go:build !production

package devmock

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestResetStopsAtBindMountedGameDirectory(t *testing.T) {
	world, external := t.TempDir(), t.TempDir()

	mount := filepath.Join(world, "sparks", "game", "data")
	if err := os.MkdirAll(mount, 0700); err != nil {
		t.Fatal(err)
	}

	keep := filepath.Join(external, "world.save")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := unix.Mount(external, mount, "", unix.MS_BIND, ""); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			t.Skip("bind mount requires mount privileges")
		}

		t.Fatal(err)
	}
	defer func() {
		if err := unix.Unmount(mount, unix.MNT_DETACH); err != nil {
			t.Fatal(err)
		}
	}()

	if err := run(t.Context(), []string{"reset"}, world, nil); !errors.Is(err, unix.EXDEV) && !errors.Is(err, unix.EBUSY) {
		t.Fatalf("reset did not stop at mount: %v", err)
	}

	if data, err := os.ReadFile(keep); err != nil || string(data) != "keep" {
		t.Fatalf("reset changed external save: %q, %v", data, err)
	}
}
