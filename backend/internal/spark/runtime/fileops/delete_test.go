package fileops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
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

func TestClearRetiredDirectoryEmptiesMultipleBatchesInPlace(t *testing.T) {
	volume := t.TempDir()

	before, err := os.Stat(volume)
	if err != nil {
		t.Fatal(err)
	}

	nested := filepath.Join(volume, "restricted")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}

	for i := range 145 {
		for _, dir := range []string{volume, nested} {
			if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := os.Chmod(nested, 0); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(nested, 0700) })

	if err := ClearRetiredDirectory(t.Context(), volume); err != nil {
		t.Fatal(err)
	}

	after, err := os.Stat(volume)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("volume root was removed or replaced: %v", err)
	}

	if entries, err := os.ReadDir(volume); err != nil || len(entries) != 0 {
		t.Fatalf("volume not empty: %v, %v", entries, err)
	}
}

func TestClearRetiredDirectoryRestoresGameOwnerAccess(t *testing.T) {
	volume := t.TempDir()
	if err := os.WriteFile(filepath.Join(volume, "old-save"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	// Keep a descriptor to the original inode, so the game need not traverse
	// the test runner's private parent directories.
	dir, err := os.Open(volume)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()

	cmd := exec.CommandContext(t.Context(), "touch", "/proc/self/fd/3/new-save")
	cmd.ExtraFiles = []*os.File{dir}

	gameUID := os.Geteuid()
	if gameUID == 0 {
		gameUID = 65534
		if err := dir.Chown(gameUID, gameUID); err != nil {
			t.Fatal(err)
		}

		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(gameUID), Gid: uint32(gameUID)}}
	}

	if err := dir.Chmod(0500 | os.ModeSticky); err != nil {
		t.Fatal(err)
	}

	if err := ClearRetiredDirectory(t.Context(), volume); err != nil {
		t.Fatal(err)
	}

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("game cannot create a save after reinstall: %v: %s", err, out)
	}

	var save syscall.Stat_t
	if err := syscall.Stat(filepath.Join(volume, "new-save"), &save); err != nil {
		t.Fatal(err)
	}

	if save.Uid != uint32(gameUID) {
		t.Fatalf("save has uid %d, want game uid %d", save.Uid, gameUID)
	}

	info, err := dir.Stat()
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0700 || info.Mode()&os.ModeSticky == 0 {
		t.Fatalf("unexpected volume permissions: %v", info.Mode())
	}

	if _, err := os.Stat(filepath.Join(volume, "old-save")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old save survived reinstall: %v", err)
	}
}

func TestClearRetiredDirectoryRejectsRootLink(t *testing.T) {
	external := t.TempDir()

	keep := filepath.Join(external, "keep")
	if err := os.WriteFile(keep, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}

	volume := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(external, volume); err != nil {
		t.Fatal(err)
	}

	if err := ClearRetiredDirectory(t.Context(), volume); err == nil {
		t.Fatal("cleared a volume symlink")
	}

	if data, err := os.ReadFile(keep); err != nil || string(data) != "untouched" {
		t.Fatalf("clearing a symlink changed its target: %q, %v", data, err)
	}
}

// Expire staging entries at a walker's cancellation checkpoint without a
// timing race or filesystem hooks in the production walker.
type expireDuringWalk struct {
	context.Context
	expire func()
}

func (c expireDuringWalk) Err() error {
	c.expire()

	return c.Context.Err()
}

func TestRemoveRetiredTreeContinuesAfterChildDisappears(t *testing.T) {
	for _, level := range []string{".", "nested/inner"} {
		t.Run(level, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "data")

			dir := filepath.Join(root, level)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}

			// Once any name has been unlinked, the small directory has been
			// listed. At least one staging name and one ordinary sibling remain,
			// independent of the filesystem's enumeration order.
			names := []string{"staging-a", "staging-b", "save-a", "save-b"}
			for _, name := range names {
				if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}

			expired := false
			ctx := expireDuringWalk{t.Context(), func() {
				if expired {
					return
				}

				for _, name := range names {
					if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
						for _, stage := range names[:2] {
							if err := os.Remove(filepath.Join(dir, stage)); err != nil && !errors.Is(err, os.ErrNotExist) {
								t.Fatal(err)
							}
						}

						expired = true

						return
					} else if err != nil {
						t.Fatal(err)
					}
				}
			}}

			if err := RemoveRetiredTree(ctx, root); err != nil {
				t.Fatal(err)
			}

			if !expired {
				t.Fatal("staging files did not expire during traversal")
			}

			if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("retirement reported success with the tree still present: %v", err)
			}
		})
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
