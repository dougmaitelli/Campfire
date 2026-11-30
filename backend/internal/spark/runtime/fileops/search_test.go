package fileops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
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

			result, err := scanFileTree(t.Context(), dir, model.FileRequest{Path: ".", Query: "match"}, model.FileResult{}, test.entries, test.depth, time.Now().Add(test.duration))
			if err != nil || !result.Incomplete || len(result.Entries) != 0 {
				t.Fatal(result, err)
			}
		})
	}
}

func TestContentSearchSkipsBinaryLinksAndStaging(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	for name, data := range map[string]string{"notes": "header\r\n" + strings.Repeat("Á", 60) + "Needle/X" + strings.Repeat("á", 60) + "\nneedle/x again", "binary": "needle/x\x00", ".campfire-upload-secret": "needle/x"} {
		if err := root.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}

	if err := root.Symlink("notes", "link"); err != nil {
		t.Fatal(err)
	}

	find := func() model.FileResult {
		got, err := searchFiles(t.Context(), root, model.FileRequest{Path: ".", Query: "needle/x", SearchContents: true}, model.FileResult{})
		if err != nil {
			t.Fatal(err)
		}

		return got
	}

	got := find()
	if got.Incomplete || len(got.Entries) != 1 || got.Entries[0].Name != "notes" {
		t.Fatal(got)
	}

	m := got.Entries[0].Match
	if m == nil || m.Line != 2 || m.Excerpt != "…"+strings.Repeat("Á", 40)+"Needle/X"+strings.Repeat("á", 40)+"…" {
		t.Fatal(m)
	}

	if err := root.WriteFile("large", make([]byte, model.FileLimit+1), 0600); err != nil {
		t.Fatal(err)
	}

	if !find().Incomplete {
		t.Fatal("missed per-file ceiling")
	}
}

type searchReadFunc func([]byte) (int, error)

func (f searchReadFunc) Read(p []byte) (int, error) { return f(p) }

func TestContentReadCancellationBetweenChunks(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	calls := 0
	dst := make([]byte, model.FileLimit)

	err := readContentChunks(ctx, searchReadFunc(func(p []byte) (int, error) {
		calls++

		if len(p) >= len(dst) {
			t.Fatal("unbounded read")
		}

		cancel()

		return len(p), nil
	}), dst)
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("got %d reads, %v", calls, err)
	}
}

func TestContentReadDeadlineDuringSlowRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()

		calls := 0

		err := readContentChunks(ctx, searchReadFunc(func(p []byte) (int, error) { calls++; time.Sleep(3 * time.Second); return len(p), nil }), make([]byte, model.FileLimit))
		if !errors.Is(err, context.DeadlineExceeded) || calls != 1 {
			t.Fatalf("got %d reads, %v", calls, err)
		}
	})
}

func TestContentSearchTotalReadBudget(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	data := []byte(strings.Repeat("z", model.FileLimit))
	for i := range 9 {
		if err := root.WriteFile(fmt.Sprint(i), data, 0600); err != nil {
			t.Fatal(err)
		}
	}

	dir, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()

	r, err := scanFileTree(t.Context(), dir, model.FileRequest{Path: ".", Query: "zz", SearchContents: true}, model.FileResult{}, 100, 64, time.Now().Add(time.Minute))
	if err != nil || !r.Incomplete || len(r.Entries) != 8 {
		t.Fatal(r, err)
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
