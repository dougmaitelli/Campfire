package fileops

import (
	"archive/zip"
	"bytes"
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/archivemanifest"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveListingSequentialFormatsAndSafety(t *testing.T) {
	for _, name := range []string{"valid.tar", "valid.tar.bz2", "valid.tar.lz", "valid.tar.xz", "link.tar", "duplicate.tar", "oversized.tar", "type-conflict.tar", "traversal.tar", "special.tar"} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join("archive", "testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()

			size, err := f.Seek(0, io.SeekEnd)
			if err != nil {
				t.Fatal(err)
			}

			items, err := archivemanifest.List(t.Context(), f, size, name)
			if name[:5] == "valid" {
				if err != nil || len(items) != 2 || items[0].Name != "world" || items[0].Kind != model.FileKindDirectory || items[1].Name != "world/save.txt" || items[1].Size == 0 {
					t.Fatalf("%+v %v", items, err)
				}
			} else if err == nil || len(items) != 0 {
				t.Fatalf("returned invalid archive: %+v %v", items, err)
			}
		})
	}
}

func TestArchiveBrowseRejectsLinkedFileAndDirectory(t *testing.T) {
	volume := t.TempDir()

	target, err := filepath.Abs(filepath.Join("archive", "testdata"))
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, filepath.Join(volume, "linked-dir")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(target, "valid.tar"), filepath.Join(volume, "linked.tar")); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(volume)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	for name, code := range map[string]model.FileErrorCode{"linked.tar": model.FileInvalid, "linked-dir/valid.tar": model.FileInvalid, "missing/archive.zip": model.FileNotFound, "missing.zip": model.FileNotFound} {
		_, err := browseArchive(t.Context(), root, model.FileRequest{Path: name})

		var problem *model.FileError
		if !errors.As(err, &problem) || problem.Code != code {
			t.Fatalf("%s: expected %s, got %v", name, code, err)
		}
	}

	if err := root.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = browseArchive(t.Context(), root, model.FileRequest{Path: "valid.tar"})

	var problem *model.FileError
	if !errors.As(err, &problem) || problem.Code != model.FileIO {
		t.Fatal("unexpected open failure", err)
	}
}

func TestBrowseZipImpliedDirectoriesAndLimits(t *testing.T) {
	var b bytes.Buffer

	build := func(names []string) {
		b.Reset()

		w := zip.NewWriter(&b)
		for _, n := range names {
			item, err := w.Create(n)
			if err != nil {
				t.Fatal(err)
			}

			if _, err := io.WriteString(item, "contents"); err != nil {
				t.Fatal(err)
			}
		}

		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	build([]string{"outer/nested/save.txt"})

	items, err := archivemanifest.List(t.Context(), bytes.NewReader(b.Bytes()), int64(b.Len()), "world.zip")
	if err != nil || len(items) != 3 || items[1].Name != "outer/nested" || items[2].Size != 8 {
		t.Fatalf("%+v %v", items, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := archivemanifest.List(ctx, bytes.NewReader(b.Bytes()), int64(b.Len()), "world.zip"); err == nil {
		t.Fatal("cancelled browse succeeded")
	}

	names := make([]string, 1000)
	for i := range names {
		names[i] = fmt.Sprintf("dir/%d", i)
	}

	build(names)

	if got, err := archivemanifest.List(t.Context(), bytes.NewReader(b.Bytes()), int64(b.Len()), "world.zip"); err == nil || len(got) != 0 {
		t.Fatal("returned over-limit manifest")
	}
}
