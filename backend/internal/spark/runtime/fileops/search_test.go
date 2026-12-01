package fileops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

func TestFilenameScanBudgetsReportIncomplete(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "nested", "match"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name           string
		entries, depth int
		duration       time.Duration
	}{{"entries", 1, 64, time.Minute}, {"depth", 100, 0, time.Minute}, {"time", 100, 64, -time.Minute}} {
		t.Run(test.name, func(t *testing.T) {
			dir, err := os.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dir.Close() }()

			result, err := scanFilenameTree(t.Context(), dir, model.FileRequest{Path: ".", Query: "match"}, model.FileResult{}, test.entries, test.depth, time.Now().Add(test.duration))
			if err != nil || !result.Incomplete || len(result.Entries) != 0 {
				t.Fatal(result, err)
			}
		})
	}
}

func TestSearchFilesScopeAndLimits(t *testing.T) {
	dir := t.TempDir()

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	for _, sub := range []string{"config/sub", "outside", "config/.campfire-upload-hidden"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}

	for _, name := range []string{"config/sub/Match.txt", "outside/match.txt", "config/.campfire-upload-hidden/match.txt", "config/sub/content.txt"} {
		if err := root.WriteFile(name, []byte("match"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	if err := root.Symlink("../outside", "config/link"); err != nil {
		t.Fatal(err)
	}

	find := func(ctx context.Context, folder, query string) (model.FileResult, error) {
		return searchFiles(ctx, root, model.FileRequest{Path: folder, Query: query}, model.FileResult{})
	}

	got, err := find(t.Context(), "config", "MATCH")
	if err != nil || got.Incomplete || len(got.Entries) != 1 || got.Entries[0].Name != "sub/Match.txt" {
		t.Fatalf("unexpected search: %+v, %v", got, err)
	}

	if _, err := find(t.Context(), "config/link", "match"); err == nil {
		t.Fatal("followed symlink root")
	}

	if _, err := find(t.Context(), ".", "   "); err == nil {
		t.Fatal("allowed empty query")
	}

	for i := range model.FileSearchResultLimit + 1 {
		if err := root.WriteFile(fmt.Sprintf("outside/match%d", i), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}

	got, err = find(t.Context(), "outside", "match")
	if err != nil || !got.Incomplete || len(got.Entries) != model.FileSearchResultLimit {
		t.Fatal("expected partial results", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := find(ctx, "config", "match"); err == nil {
		t.Fatal("ignored cancellation")
	}
}
