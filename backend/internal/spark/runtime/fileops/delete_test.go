package fileops

import (
	"campfire/internal/shared/model"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDeleteUsesConfirmedEntryKind(t *testing.T) {
	dir := t.TempDir()

	m := New(Host{})
	defer m.Close()

	d := model.Deployment{ServerID: "game"}
	q := model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationDelete, Path: "target", ExpectedKind: model.FileKindFile}

	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}

	run := func() error { _, err := m.Files(t.Context(), d, dir, &State{}, q); return err }

	conflict := func(err error) {
		t.Helper()

		var e *model.FileError
		if !errors.As(err, &e) || e.Code != model.FileConflict {
			t.Fatalf("expected kind conflict, got %v", err)
		}
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}

	conflict(run())

	if b, err := os.ReadFile(filepath.Join(target, "keep")); err != nil || string(b) != "data" {
		t.Fatalf("file confirmation damaged directory: %q %v", b, err)
	}

	q.ExpectedKind = model.FileKindDirectory

	if err := run(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}

	conflict(run())

	q.ExpectedKind = model.FileKindFile

	if err := run(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("target not deleted", err)
	}
}
