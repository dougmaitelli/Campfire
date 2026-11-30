package fileops

import (
	"campfire/internal/shared/model"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestDiskUsageCountsOnlyVisibleRegularFiles(t *testing.T) {
	dir := t.TempDir()

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	if err := os.MkdirAll(filepath.Join(dir, "world/region"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := root.Mkdir("empty", 0700); err != nil {
		t.Fatal(err)
	}

	if err := root.WriteFile("world/region/chunk", []byte("12345"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := root.WriteFile("world/.campfire-upload-test", []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := root.Symlink("world", "alias"); err != nil {
		t.Fatal(err)
	}

	r, err := scanDiskUsage(t.Context(), root, model.FileRequest{Path: "."})
	if err != nil || r.Incomplete || len(r.Entries) != 3 {
		t.Fatal(r, err)
	}

	for _, e := range r.Entries {
		want := int64(5)
		if e.Name == "empty" {
			want = 0
		}

		if e.Kind != model.FileKindDirectory || e.FolderBytes == nil || *e.FolderBytes != want || e.SizePartial {
			t.Fatal(e)
		}
	}

	if _, err := scanDiskUsage(t.Context(), root, model.FileRequest{Path: "alias"}); err == nil {
		t.Fatal("followed linked scan root")
	}
}
func TestDiskUsageBudgetPropagatesLowerBound(t *testing.T) {
	dir := t.TempDir()

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	if err := root.Mkdir("large", 0700); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 4100; i++ {
		if err := root.WriteFile(fmt.Sprintf("large/%d", i), []byte("a"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	r, err := scanDiskUsage(t.Context(), root, model.FileRequest{Path: "."})
	if err != nil || !r.Incomplete || len(r.Entries) != 1 {
		t.Fatal(len(r.Entries), r.Incomplete, err)
	}

	large := r.Entries[0]
	if large.Name != "large" || !large.SizePartial || large.FolderBytes == nil || *large.FolderBytes != 4095 {
		t.Fatal(large)
	}
}
