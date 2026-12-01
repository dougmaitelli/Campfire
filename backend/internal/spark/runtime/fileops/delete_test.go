package fileops

import (
	"campfire/internal/shared/model"
	"errors"
	"os"
	"path/filepath"
	"testing"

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
}

func TestDeleteUsesConfirmedEntryKind(t *testing.T) {
	dir := t.TempDir()

	m := New(Host{})
	defer m.Close()

	d := model.Deployment{ServerID: "game"}
	q := model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationDelete, Path: "target", ExpectedKind: model.FileKindFile}

	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}

	run := func() error { _, err := m.Files(t.Context(), d, dir, &State{}, q); return err }

	conflict := func(err error) {
		t.Helper()

		var e *model.FileError
		if !errors.As(err, &e) || e.Code != model.FileConflict {
			t.Fatalf("expected kind conflict, got %v", err)
		}
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	conflict(run())

	if b, err := os.ReadFile(filepath.Join(target, "keep")); err != nil || string(b) != "data" {
		t.Fatalf("file confirmation damaged directory: %q %v", b, err)
	}

	q.ExpectedKind = model.FileKindDirectory

	if err := run(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}

	conflict(run())

	q.ExpectedKind = model.FileKindFile

	if err := run(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("target not deleted", err)
	}
}
