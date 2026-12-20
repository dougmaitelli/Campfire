package fileops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

func runCopy(ctx context.Context, m *Manager, volume, src, dst string) error {
	_, err := m.Files(ctx, model.Deployment{ServerID: "server"}, volume, &State{}, model.FileRequest{Operation: model.FileOperationCopy, ServerID: "server", Path: src, Destination: dst})
	return err
}

func TestCopyPublishesOnlyWhenComplete(t *testing.T) {
	for _, collision := range []bool{true, false} {
		t.Run(map[bool]string{true: "collision", false: "cancel"}[collision], func(t *testing.T) {
			volume := t.TempDir()
			src := filepath.Join(volume, "world")
			dst := filepath.Join(volume, "backup")

			if err := os.Mkdir(src, 0700); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(filepath.Join(src, "save"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			m := New(Host{FileOwner: func(f *os.File, _ string) error {
				info, err := f.Stat()
				if err != nil || !info.IsDir() {
					return err
				}

				if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("partial destination visible", err)
				}

				if !collision {
					cancel()
					return nil
				}

				if err := os.Mkdir(dst, 0700); err != nil {
					return err
				}

				if err := os.Chmod(dst, 0751); err != nil {
					return err
				}

				return os.WriteFile(filepath.Join(dst, "keep"), []byte("keep"), 0600)
			}})
			defer m.Close()

			if err := runCopy(ctx, m, volume, "world", "backup"); err == nil {
				t.Fatal("copy unexpectedly published")
			}

			if collision {
				st, err := os.Stat(dst)
				if err != nil || st.Mode().Perm() != 0751 {
					t.Fatal(st, err)
				}

				entries, err := os.ReadDir(dst)
				if err != nil || len(entries) != 1 || entries[0].Name() != "keep" {
					t.Fatal(entries, err)
				}
			} else if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}

			entries, err := os.ReadDir(volume)
			if err != nil {
				t.Fatal(err)
			}

			for _, e := range entries {
				if ReservedPath(e.Name()) {
					t.Fatalf("leaked %s", e.Name())
				}
			}
		})
	}
}

func TestCopyDestinationFitsBrowserLimits(t *testing.T) {
	volume := t.TempDir()

	// Keep the temporary directory prefix out of the host's path length limit.
	root, err := os.OpenRoot(volume)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	m := New(Host{FileOwner: func(*os.File, string) error { return nil }})
	defer m.Close()

	if err := os.MkdirAll(filepath.Join(volume, "src", "child"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(volume, "src", "child", "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	// The suffix new/child/file uses 14 bytes of the 1024-byte relative path.
	longPrefix := strings.Repeat(strings.Repeat("x", 251)+"/", 4)
	for _, tc := range []struct {
		name, parent string
		ok           bool
	}{
		{"at-depth", strings.Repeat("d/", model.MaxFolderDepth-2), true},
		{"past-depth", strings.Repeat("d/", model.MaxFolderDepth-1), false},
		{"at-length", longPrefix + "a/", true},
		{"past-length", longPrefix + "ab/", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := root.MkdirAll(tc.parent, 0700); err != nil {
				t.Fatal(err)
			}

			dst := tc.parent + "new"

			err := runCopy(t.Context(), m, volume, "src", dst)
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}

				if _, err := root.Stat(filepath.Join(dst, "child", "file")); err != nil {
					t.Fatal(err)
				}
			} else {
				var fe *model.FileError
				if !errors.As(err, &fe) || fe.Code != model.FileLimitExceeded {
					t.Fatal(err)
				}

				if _, err := root.Stat(dst); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("published invalid copy", err)
				}
			}
		})
	}
}
