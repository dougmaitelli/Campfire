package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/devfixture"
	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"
)

func TestBackupUploadUsesStateStorageAndReservesAggregateCapacity(t *testing.T) {
	const size = 65 << 20

	directory := filepath.Join(t.TempDir(), "backup-imports")
	imports := NewBackupImports(directory, size)
	// The deployment's /tmp can be too small or unavailable for large archives.
	t.Setenv("TMPDIR", filepath.Join(directory, "unavailable"))

	token, err := imports.Begin(1, "server", size, model.DefaultUploadLimit)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { imports.Cancel(1, token) })

	if _, err := imports.Begin(2, "other", 1, model.DefaultUploadLimit); err == nil {
		t.Fatal("aggregate staging budget was exceeded")
	}

	err = imports.With(1, token, func(upload *BackupUpload) error {
		if !strings.HasPrefix(upload.file.Name(), directory+string(os.PathSeparator)) {
			t.Fatal("upload was not staged on the configured volume")
		}

		data := make([]byte, model.FileLimit)
		for upload.buffer.Offset < size {
			if err := upload.Chunk(upload.buffer.Offset, data[:min(int64(len(data)), size-upload.buffer.Offset)]); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	imports.Cancel(1, token)

	next, err := imports.Begin(2, "other", size, model.DefaultUploadLimit)
	if err != nil {
		t.Fatal("cancellation did not release staging capacity", err)
	}

	imports.Cancel(2, next)

	entries, err := os.ReadDir(filepath.Join(directory, "uploads"))
	if err != nil || len(entries) != 0 {
		t.Fatal("staging retained credential-bearing archives", err)
	}
}

func TestPublishedBackupReleasesCapacityAndRechecksAccess(t *testing.T) {
	f := newTransferFixture(t)
	deployment := f.service.Lifecycle
	ctx := t.Context()

	ember, err := deployment.Embers.Get(ctx, f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	manifest := backuparchive.Manifest{Format: backuparchive.Format, BackupOptions: model.BackupOptions{Mode: model.BackupModeFull, Definition: model.NewBackupDefinition(f.server, ember)}}

	metadata, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	archive, err := devfixture.Archive(map[string]string{model.BackupMetadataName: string(metadata)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	size := int64(len(archive))
	imports := NewBackupImports(t.TempDir(), size)
	owner, id := f.server.OwnerUserID, f.server.ID

	token, err := imports.Begin(owner, id, size, size)
	if err != nil {
		t.Fatal(err)
	}
	defer imports.Cancel(owner, token)

	err = imports.With(owner, token, func(u *BackupUpload) error {
		if err := u.Chunk(0, archive); err != nil {
			return err
		}

		if err := u.Inspect(ctx); err != nil {
			return err
		}

		return u.Publish(ctx, deployment, nil, id, func() error { return nil })
	})
	if err != nil {
		t.Fatal(err)
	}

	err = imports.With(owner, token, func(u *BackupUpload) error {
		return u.Publish(ctx, deployment, nil, id, func() error { return repository.ErrAccessDenied })
	})
	if !errors.Is(err, repository.ErrAccessDenied) {
		t.Fatal("publication receipt bypassed current access", err)
	}

	next, err := imports.Begin(owner, id, size, size)
	if err != nil {
		t.Fatal("published receipt still consumes staging capacity", err)
	}

	imports.Cancel(owner, next)
}

func TestBackupUploadsAreOwnerBoundCompleteAndCleaned(t *testing.T) {
	imports := NewBackupImports(t.TempDir(), model.DefaultUploadLimit)

	token, err := imports.Begin(1, "server", 4, model.DefaultUploadLimit)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { imports.Cancel(1, token) })

	if err := imports.With(2, token, func(*BackupUpload) error { t.Fatal("another account accessed upload"); return nil }); err == nil {
		t.Fatal("owner boundary missing")
	}

	err = imports.With(1, token, func(upload *BackupUpload) error {
		info, err := os.Stat(upload.file.Name())
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("upload buffer is not private", info, err)
		}

		directory, err := os.Stat(filepath.Dir(upload.file.Name()))
		if err != nil || directory.Mode().Perm() != 0700 {
			t.Fatal("upload storage is not private", directory, err)
		}

		if err := upload.Chunk(1, []byte("bad")); err == nil {
			t.Fatal("accepted out-of-order chunk")
		}

		if err := upload.Chunk(0, []byte("12345")); err == nil {
			t.Fatal("accepted overflow")
		}

		if err := upload.Inspect(t.Context()); err == nil {
			t.Fatal("accepted incomplete upload")
		}

		if err := upload.Chunk(0, []byte("1234")); err != nil {
			t.Fatal(err)
		}

		if err := upload.Inspect(t.Context()); err == nil {
			t.Fatal("accepted invalid gzip")
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	imports.Cancel(1, token)

	if err := imports.With(1, token, func(*BackupUpload) error { return nil }); err == nil {
		t.Fatal("cancelled upload survived")
	}

	if _, err := imports.Begin(1, "server", 5, 4); err == nil {
		t.Fatal("accepted upload above limit")
	}
}
