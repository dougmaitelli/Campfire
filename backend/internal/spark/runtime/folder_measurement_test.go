package runtime

import (
	"campfire/internal/shared/model"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMaintenanceDrainsFolderWalkBeforeDeleting(t *testing.T) {
	m, d := fileTestManager(t)

	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	w := &folderWalk{cancel: cancel, done: make(chan struct{})}
	e.measurement = w
	answer := make(chan error, 1)

	go func() {
		_, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionDelete, OperationID: "delete-test"})
		answer <- err
	}()

	select {
	case <-ctx.Done():
	case err := <-answer:
		close(w.done)
		t.Fatalf("maintenance returned before cancelling: %v", err)
	case <-time.After(time.Second):
		close(w.done)
		t.Fatal("measurement not cancelled")
	}

	select {
	case err := <-answer:
		t.Fatalf("maintenance passed an undrained walk: %v", err)
	default:
	}

	close(w.done)

	if err := <-answer; err != nil {
		t.Fatal(err)
	}
}

func TestExtractionRefreshesFolderCacheWithoutPolling(t *testing.T) {
	f := newExtractionFixture(t, map[string]string{"payload": "content"})

	size := func() int64 {
		t.Helper()

		r, err := f.m.Files(t.Context(), f.d, model.FileRequest{ServerID: f.d.ServerID, Path: ".", Operation: model.FileOperationDiskUsage})
		if err != nil || len(r.Entries) != 1 || r.Entries[0].FolderBytes == nil {
			t.Fatal(r, err)
		}

		return *r.Entries[0].FolderBytes
	}
	if size() != 0 {
		t.Fatal("expected an empty destination")
	}

	f.call(t, model.FileOperationExtractStart, nil)

	until := time.Now().Add(2 * time.Second)
	for f.m.fileOperations.Active(f.d.ServerID) {
		if time.Now().After(until) {
			t.Fatal("extract did not finish")
		}

		time.Sleep(time.Millisecond)
	}

	if size() != 7 {
		t.Fatal("extraction did not invalidate cached total")
	}
}

func TestArchivePublicationRefreshesFolderCacheWithoutStatusPolling(t *testing.T) {
	m, d := fileTestManager(t)

	volume, _ := m.volume(d.ServerID)
	if err := os.Mkdir(filepath.Join(volume, "out"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(volume, "source"), []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}

	measure := func() int64 {
		t.Helper()

		r, err := m.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationDiskUsage, Path: "."})
		if err != nil || len(r.Entries) != 1 || r.Entries[0].FolderBytes == nil {
			t.Fatal(r, err)
		}

		return *r.Entries[0].FolderBytes
	}
	if measure() != 0 {
		t.Fatal("folder not empty")
	}

	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)

	m.FileOwner = func(*os.File, string) error { close(started); <-release; return nil }

	q := model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationCompressStart, Path: "source", Destination: "out/test.zip", CompressionOwner: "owner", Compression: &model.CompressionRequest{ID: "12345678901234567890123456789012"}}
	if _, err := m.Files(t.Context(), d, q); err != nil {
		t.Fatal(err)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("writer did not start")
	}

	q.Operation = model.FileOperationCompressStatus
	if _, err := m.Files(t.Context(), d, q); err != nil {
		t.Fatal(err)
	}

	if measure() != 0 {
		t.Fatal("status changed cached total")
	}

	release <- struct{}{}

	until := time.Now().Add(2 * time.Second)
	for m.fileOperations.Active(d.ServerID) {
		if time.Now().After(until) {
			t.Fatal("publication timed out")
		}

		time.Sleep(time.Millisecond)
	}

	if measure() == 0 {
		t.Fatal("worker publication did not invalidate cache")
	}
}
