package fileops

import (
	"bytes"
	"campfire/internal/shared/model"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestChecksumFile(t *testing.T) {
	dir := t.TempDir()

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	if err := os.WriteFile(filepath.Join(dir, "empty"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	q := model.FileRequest{Path: "empty"}

	r, err := checksumFile(t.Context(), root, q)
	if err != nil || r.SHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatal(r, err)
	}

	data := bytes.Repeat([]byte{0, 0xff, 1}, 100000)
	if err := os.WriteFile(filepath.Join(dir, "binary"), data, 0600); err != nil {
		t.Fatal(err)
	}

	q.Path = "binary"

	r, err = checksumFile(t.Context(), root, q)
	if err != nil || r.SHA256 != FileRevision(data) {
		t.Fatal(r, err)
	}

	if err := os.Symlink("empty", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"link", ".", "missing"} {
		q.Path = path
		if r, err := checksumFile(t.Context(), root, q); err == nil || r.SHA256 != "" {
			t.Fatal(path, r, err)
		}
	}
}

func TestChecksumRequiresEOFAtReportedSize(t *testing.T) {
	for _, size := range []int{0, 3} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "virtual"), make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}

		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}

		f, stat, err := openDataRegular(root, "virtual")
		if err != nil {
			t.Fatal(err)
		}

		_ = f.Close()
		digest, err := checksumOpened(t.Context(), root, "virtual", bytes.NewReader(make([]byte, size+1)), stat)
		_ = root.Close()

		var problem *model.FileError
		if digest != "" || !errors.As(err, &problem) || problem.Code != model.FileConflict {
			t.Fatalf("size=%d: %q %v", size, digest, err)
		}
	}
}

type onFirstRead struct {
	io.Reader
	change func()
}

func (r *onFirstRead) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if r.change != nil {
		r.change()
		r.change = nil
	}

	return n, err
}
func TestChecksumRejectsChangesAndCancellation(t *testing.T) {
	for _, mode := range []string{"overwrite", "replace", "truncate", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			data := bytes.Repeat([]byte{0xff, 0}, 1<<18)

			name := filepath.Join(dir, "save")
			if err := os.WriteFile(name, data, 0600); err != nil {
				t.Fatal(err)
			}

			// Make the in-place overwrite distinct even on coarse timestamp filesystems.
			if err := os.Chtimes(name, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
				t.Fatal(err)
			}

			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}

			defer func() { _ = root.Close() }()

			f, stat, err := openDataRegular(root, "save")
			if err != nil {
				t.Fatal(err)
			}

			defer func() { _ = f.Close() }()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			reader := onFirstRead{Reader: f, change: func() {
				var err error

				switch mode {
				case "cancel":
					cancel()
				case "truncate":
					err = os.Truncate(name, 0)
				case "overwrite":
					err = os.WriteFile(name, bytes.Repeat([]byte{'a'}, len(data)), 0600)
				case "replace":
					if err = os.WriteFile(name+".new", data, 0600); err == nil {
						err = os.Rename(name+".new", name)
					}
				}

				if err != nil {
					t.Fatal(err)
				}
			}}
			digest, err := checksumOpened(ctx, root, "save", &reader, stat)

			var problem *model.FileError
			if digest != "" || !errors.As(err, &problem) || mode != "cancel" && problem.Code != model.FileConflict {
				t.Fatalf("%q %v", digest, err)
			}
		})
	}
}
