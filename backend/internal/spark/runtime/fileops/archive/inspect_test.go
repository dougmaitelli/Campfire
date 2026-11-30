package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"campfire/internal/shared/model"
	"compress/gzip"
	"errors"
	"io"
	"strings"
	"testing"
)

// Change the original directory immediately after its snapshot is copied. No
// later validation or metadata parse may consult the original file again.
type changingZIP struct {
	*bytes.Reader
	data      []byte
	directory int
	captured  bool
}

func (r *changingZIP) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.Reader.ReadAt(p, off)
	if int(off) == r.directory {
		r.captured = true
		clear(r.data[r.directory:])
	}

	return n, err
}
func TestInspectZIPUsesSingleDirectorySnapshot(t *testing.T) {
	var b bytes.Buffer

	w := zip.NewWriter(&b)
	if _, err := w.Create("world/save.txt"); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	r := &changingZIP{Reader: bytes.NewReader(b.Bytes()), data: b.Bytes(), directory: bytes.Index(b.Bytes(), []byte("PK\x01\x02"))}

	var names []string

	err := Inspect(t.Context(), r, int64(b.Len()), "world.zip", 2, func(e Entry) error { names = append(names, e.Name); return nil })
	if err != nil || !r.captured || len(names) != 1 || names[0] != "world/save.txt" {
		t.Fatalf("unexpected snapshot listing %v: %v", names, err)
	}
}

func TestDecodedTarBudgetCountsMetadataAndPadding(t *testing.T) {
	var raw bytes.Buffer

	tw := tar.NewWriter(&raw)
	if err := tw.WriteHeader(&tar.Header{Name: "empty.txt", Mode: 0600, PAXRecords: map[string]string{"comment": strings.Repeat("a", 4096)}}); err != nil {
		t.Fatal(err)
	}

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	var compressed bytes.Buffer

	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}

	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	for _, budget := range []int{1024, raw.Len() - 1, raw.Len()} {
		visits := 0

		err := Unarchive(t.Context(), bytes.NewReader(compressed.Bytes()), int64(compressed.Len()), "data.tar.gz", ReadLimits{MaxEntries: 1, MaxBytes: 1024, MaxDecodedTarBytes: int64(budget)}, func(_ Entry, _ io.Reader) error { visits++; return nil })
		if budget == raw.Len() {
			if err != nil || visits != 1 {
				t.Fatalf("exact budget: visits=%d err=%v", visits, err)
			}

			continue
		}

		var problem *model.FileError
		if !errors.As(err, &problem) || problem.Code != model.FileLimitExceeded {
			t.Fatalf("budget %d: got %v", budget, err)
		}

		if budget == 1024 && visits != 0 {
			t.Fatal("member visited past metadata limit")
		}
	}
}
