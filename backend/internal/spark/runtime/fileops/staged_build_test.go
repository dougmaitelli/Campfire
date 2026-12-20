package fileops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLegacyPublicationPinsDirectoriesWithoutFollowingLinks(t *testing.T) {
	volume := t.TempDir()

	base, err := os.Open(volume)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = base.Close() }()

	if err := os.MkdirAll(filepath.Join(volume, "a/b"), 0700); err != nil {
		t.Fatal(err)
	}

	dir, err := walkPublicationDir(base, "a/b")
	if err != nil {
		t.Fatal(err)
	}

	_ = dir.Close()

	if err := os.Symlink("a", filepath.Join(volume, "link")); err != nil {
		t.Fatal(err)
	}

	if dir, err := walkPublicationDir(base, "link/b"); err == nil {
		_ = dir.Close()

		t.Fatal("followed link")
	}

	host, err := os.Open("/")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = host.Close() }()

	boundary := "proc/self"
	if runtime.GOOS == "darwin" {
		boundary = "dev/fd"
	}

	if dir, err := walkPublicationDir(host, boundary); !errors.Is(err, unix.EXDEV) {
		if dir != nil {
			_ = dir.Close()
		}

		t.Fatalf("expected mount boundary on /%s: %v", boundary, err)
	}
}

// The coordinator, not the operation's builder, owns visibility and cleanup.
func TestStagedPublicationContract(t *testing.T) {
	for _, action := range []string{"publish", "error", "cancel", "collision"} {
		t.Run(action, func(t *testing.T) {
			volume := t.TempDir()

			root, err := os.OpenRoot(volume)
			if err != nil {
				t.Fatal(err)
			}

			defer func() { _ = root.Close() }()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			err = publishNew(ctx, root, "result", func(_ *os.File, s *privateStage) error {
				fd, err := unix.Openat(int(s.dir.Fd()), s.name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0600)
				if err != nil {
					return err
				}

				f := os.NewFile(uintptr(fd), s.name)

				_, err = f.WriteString("complete")
				if err = errors.Join(err, f.Close()); err != nil {
					return err
				}

				if _, err := root.Stat("result"); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("destination visible during build", err)
				}

				switch action {
				case "error":
					return errors.New("interrupted build")
				case "cancel":
					cancel()
				case "collision":
					return root.WriteFile("result", []byte("other writer"), 0600)
				}

				return nil
			})
			if (err == nil) != (action == "publish") {
				t.Fatalf("unexpected publication result: %v", err)
			}

			data, err := root.ReadFile("result")

			switch action {
			case "publish":
				if err != nil || string(data) != "complete" {
					t.Fatal(string(data), err)
				}
			case "collision":
				if err != nil || string(data) != "other writer" {
					t.Fatal(string(data), err)
				}
			default:
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("published incomplete result", err)
				}
			}

			entries, err := os.ReadDir(volume)
			if err != nil {
				t.Fatal(err)
			}

			for _, entry := range entries {
				if ReservedPath(entry.Name()) {
					t.Fatal("orphaned stage", entry.Name())
				}
			}
		})
	}
}
