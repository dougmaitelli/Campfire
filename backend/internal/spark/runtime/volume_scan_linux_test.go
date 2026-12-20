package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

func TestDiskScanSkipsNestedBindMount(t *testing.T) {
	m, d := fileTestManager(t)
	d.Configuration.DiskMB = 1
	volume, outside := filepath.Join(m.root(d.ServerID), "data"), t.TempDir()

	mount := filepath.Join(volume, "mount")
	if err := os.Mkdir(mount, 0700); err != nil {
		t.Fatal(err)
	}

	world := filepath.Join(outside, "world")
	if err := os.WriteFile(world, nil, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(world, (1<<20)+1); err != nil {
		t.Fatal(err)
	}

	if err := unix.Mount(outside, mount, "", unix.MS_BIND, ""); err != nil {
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

	if err := liveDiskCheck(t.Context(), volume, 1); err != nil {
		t.Fatalf("live check charged files on a nested mount: %v", err)
	}

	m.Ownership = func(string, string) error { return nil }
	if status := awaitOperation(t, m, d, "install", "install"); status.OperationState != model.OperationSucceeded {
		t.Fatalf("install under software allocation: %+v", status)
	}

	write := model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationWrite, Path: "notes", Revision: "absent", Data: []byte("a")}
	if _, err := m.Files(t.Context(), d, write); err != nil {
		t.Fatalf("small write charged files on a nested mount: %v", err)
	}

	// Fill the game data mount to its exact logical limit.
	if err := os.Truncate(filepath.Join(volume, "notes"), 1<<20); err != nil {
		t.Fatal(err)
	}

	write.Path = "extra"
	_, err := m.Files(t.Context(), d, write)

	var fileErr *model.FileError
	if !errors.As(err, &fileErr) || fileErr.Code != model.FileLimitExceeded {
		t.Fatalf("write beyond same-mount allocation: %v", err)
	}
}
