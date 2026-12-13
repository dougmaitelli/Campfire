package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

func TestDiskScanPinsListedDirectory(t *testing.T) {
	base := t.TempDir()
	volume := filepath.Join(base, "volume")

	saves := filepath.Join(volume, "saves")
	if err := os.MkdirAll(saves, 0700); err != nil {
		t.Fatal(err)
	}

	world := filepath.Join(saves, "world")
	if err := os.WriteFile(world, nil, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(world, (1<<20)+1); err != nil {
		t.Fatal(err)
	}

	// Rotate a save directory after its names have been read. An empty file
	// at the same pathname must not replace the inode in the pinned listing.
	ctx := &rotatingDiskContext{Context: t.Context(), rotate: func() {
		if err := os.Rename(saves, filepath.Join(base, "previous")); err != nil {
			t.Fatal(err)
		}

		if err := os.Mkdir(saves, 0700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(world, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}}
	ctx.remaining.Store(3)

	if err := liveDiskCheck(ctx, volume, 1); err == nil || err.Error() != "server data exceeds its disk allocation" {
		t.Fatalf("replacement hid the original save: %v", err)
	}

	if _, err := os.Stat(filepath.Join(base, "previous", "world")); err != nil {
		t.Fatalf("save directory did not rotate during the scan: %v", err)
	}
}

func TestDiskScanRequiresVolumeDirectory(t *testing.T) {
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}

	for _, scan := range []diskScan{liveDiskCheck, diskCheck} {
		if err := scan(t.Context(), link, 1); err == nil {
			t.Fatal("accepted a symlink instead of the volume directory")
		}

		if err := scan(t.Context(), link+"-missing", 1); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing volume: %v", err)
		}
	}
}

func TestDiskScanCountsLogicalFileNames(t *testing.T) {
	volume := t.TempDir()

	private := filepath.Join(volume, ".campfire-upload-save")
	if err := os.WriteFile(private, nil, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(private, 1<<20); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(private, filepath.Join(volume, "link")); err != nil {
		t.Fatal(err)
	}

	if err := diskCheck(t.Context(), volume, 1); err != nil {
		t.Fatalf("symlink counted at exact limit: %v", err)
	}

	if err := os.Link(private, filepath.Join(volume, "save")); err != nil {
		t.Fatal(err)
	}

	if err := diskCheck(t.Context(), volume, 1); err == nil || err.Error() != "server data exceeds its disk allocation" {
		t.Fatalf("did not charge both regular file names at their logical size: %v", err)
	}
}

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
