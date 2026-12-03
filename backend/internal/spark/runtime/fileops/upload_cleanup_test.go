package fileops

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/upload"
)

func TestUploadCleanupScansPeriodicallyAndExpiresActiveSessions(t *testing.T) {
	m := New(Host{FileOwner: func(*os.File, string) error { return nil }})
	t.Cleanup(m.Close)

	d := model.Deployment{ServerID: "test-server"}
	directory := t.TempDir()
	old := time.Now().Add(-2 * time.Hour)
	staging := func(name string, folder bool) string {
		t.Helper()

		path := filepath.Join(directory, name)
		if folder {
			if err := os.MkdirAll(path, 0700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte{1}, 0600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}

		return path
	}
	first := staging(UploadStagingPrefix+rand.Text(), false)

	archive := staging(ArchiveStagingPrefix+rand.Text(), false)

	protectedDirs := []string{".campfire-upload-notes", ".campfire-archive-notes", UploadStagingPrefix + rand.Text(), ArchiveStagingPrefix + rand.Text()}
	for _, name := range protectedDirs {
		dir := staging(name, true)
		if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}

		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}

	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	id := rand.Text()
	activeName := UploadStagingPrefix + id

	buf, err := upload.CreateAt(root, activeName, -1, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer buf.Close()

	active := filepath.Join(directory, activeName)
	if err := os.Chtimes(active, old, old); err != nil {
		t.Fatal(err)
	}

	entry := &State{}
	entry.uploads = map[string]*fileUpload{id: {buffer: buf, temporary: filepath.Base(active), touched: time.Now()}}
	call := func() {
		t.Helper()

		if _, err := m.Files(t.Context(), d, directory, entry, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationList, Path: "."}); err != nil {
			t.Fatal(err)
		}
	}

	call()

	for _, name := range protectedDirs {
		if data, err := os.ReadFile(filepath.Join(directory, name, "keep")); err != nil || string(data) != "keep" {
			t.Fatal("cleanup changed an unrelated directory", name, err)
		}
	}

	for _, path := range []string{first, archive} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("initial discovery did not remove abandoned staging", path, err)
		}
	}

	if _, err := os.Stat(active); err != nil {
		t.Fatal("discovery removed an active upload", err)
	}

	second := staging(UploadStagingPrefix+rand.Text(), false)
	entry.uploads[id].touched = old

	call()

	if _, err := os.Stat(second); err != nil {
		t.Fatal("file request repeated the directory scan before its interval", err)
	}

	if _, err := os.Stat(active); !errors.Is(err, os.ErrNotExist) || len(entry.uploads) != 0 {
		t.Fatal("throttled discovery prevented active-session expiry", err)
	}

	entry.lastUploadScan = time.Now().Add(-uploadScanInterval)

	call()

	if _, err := os.Stat(second); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("periodic discovery did not resume", err)
	}
}
