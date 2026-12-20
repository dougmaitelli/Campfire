package fileops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

func TestDeleteStopsAtBindMount(t *testing.T) {
	dir, external := t.TempDir(), t.TempDir()

	mount := filepath.Join(dir, "parent", "mount")
	if err := os.MkdirAll(mount, 0700); err != nil {
		t.Fatal(err)
	}

	keep := filepath.Join(external, "keep")
	if err := os.WriteFile(keep, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := unix.Mount(external, mount, "", unix.MS_BIND, ""); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			t.Skip("bind mount requires mount privileges")
		}

		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := unix.Unmount(mount, unix.MNT_DETACH); err != nil {
			t.Error(err)
		}
	})

	m := New(Host{})
	defer m.Close()

	d := model.Deployment{ServerID: "game"}

	for _, p := range []string{"parent", "parent/mount", "parent/mount/keep"} {
		for _, typed := range []bool{false, true} {
			var kind model.FileKind
			if typed {
				kind = model.FileKindDirectory
				if p == "parent/mount/keep" {
					kind = model.FileKindFile
				}
			}

			_, err := m.Files(t.Context(), d, dir, &State{}, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationDelete, Path: p, ExpectedKind: kind})

			var ferr *model.FileError
			if !errors.As(err, &ferr) || ferr.Code != model.FileConflict {
				t.Fatalf("delete %s (%s): %v", p, kind, err)
			}

			if data, err := os.ReadFile(keep); err != nil || string(data) != "untouched" {
				t.Fatalf("external data changed: %q %v", data, err)
			}
		}
	}

	if err := RemoveRetiredTree(t.Context(), filepath.Join(dir, "parent")); !errors.Is(err, unix.EBUSY) && !errors.Is(err, unix.EXDEV) {
		t.Fatalf("retiring a transfer tree containing a mount: %v", err)
	}

	for _, volume := range []string{filepath.Dir(mount), mount} {
		if err := ClearRetiredDirectory(t.Context(), volume); !errors.Is(err, unix.EBUSY) && !errors.Is(err, unix.EXDEV) {
			t.Fatalf("clearing %s crossed mount: %v", volume, err)
		}
	}

	if data, err := os.ReadFile(keep); err != nil || string(data) != "untouched" {
		t.Fatalf("retirement changed mounted data: %q %v", data, err)
	}
}
