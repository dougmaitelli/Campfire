package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"
)

func backupCapacityFixture(t *testing.T) (*Manager, model.Deployment, []byte) {
	t.Helper()

	m, d := fileTestManager(t)
	ember := model.Ember{ID: d.Configuration.EmberID, Schema: 1, Name: "Test game", Images: map[string]string{"default": d.Configuration.Image}, Startup: d.Ember.Startup, WorkDir: d.Ember.WorkDir, User: d.Ember.User, Variables: []model.Variable{{Name: "SECONDS", Default: "3600", Editable: true}}, Installer: d.Ember.Installer}
	configuration := model.ServerConfiguration{Name: "Test server", EmberID: ember.ID, Image: d.Configuration.Image, Variables: map[string]string{"SECONDS": "3600"}, CPULimit: 1, MemoryMB: 128}
	manifest := backuparchive.Manifest{Format: backuparchive.Format, BackupOptions: model.BackupOptions{Mode: model.BackupModeFull, Definition: model.NewBackupDefinition(model.Server{ServerConfiguration: configuration}, ember)}}

	metadata, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	data, err := devfixture.Archive(map[string]string{model.BackupMetadataName: string(metadata)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	directory := filepath.Join(m.root(d.ServerID), "backups")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}

	for i := range backupArchiveLimit - 1 {
		if err := os.WriteFile(filepath.Join(directory, fmt.Sprintf("full-fixture-%04d.tar.gz", i)), data, 0600); err != nil {
			t.Fatal(err)
		}
	}

	return m, d, data
}

func requireBackupCapacityError(t *testing.T, err error) {
	t.Helper()

	var failure *model.FileError
	if !errors.As(err, &failure) || failure.Code != model.FileLimitExceeded {
		t.Fatalf("expected backup capacity error, got %v", err)
	}
}

func TestBackupCapacityRecoversAbandonedStagesOnRestart(t *testing.T) {
	m, d, _ := backupCapacityFixture(t)
	m.Close()

	directory := filepath.Join(m.root(d.ServerID), "backups")
	for _, prefix := range []string{".offhost-", ".partial-", backupUploadPrefix} {
		file, err := os.CreateTemp(directory, prefix)
		if err != nil {
			t.Fatal(err)
		}

		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}

	restarted := newTestManager(t.Context(), m.Directory)
	t.Cleanup(restarted.Close)
	restarted.Docker = m.Docker

	listed, err := restarted.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationBackupList})
	if err != nil || len(listed.Entries) != backupArchiveLimit-1 {
		t.Errorf("catalog after restart: %d %v", len(listed.Entries), err)
	}

	if _, err := restarted.Files(t.Context(), d, model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationBackupUploadBegin, Path: "full-retry.tar.gz", Size: 1}); err != nil {
		t.Fatal("abandoned stages blocked the last slot", err)
	}
}

func TestBackupStageCleanupPreservesUnrelatedEntries(t *testing.T) {
	node := t.TempDir()

	directory := filepath.Join(node, "server", "backups")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}

	keep := []string{".offhost-", ".offhost-notes", ".partial-12.old", ".partial-01", ".offhost-4294967296", "full-saved.tar.gz"}
	for _, name := range keep {
		if err := os.WriteFile(filepath.Join(directory, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Symlink("full-saved.tar.gz", filepath.Join(directory, ".offhost-123")); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(directory, ".partial-456"), 0700); err != nil {
		t.Fatal(err)
	}

	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, backupUploadPrefix+"789"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(node, "other"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(external, filepath.Join(node, "other", "backups")); err != nil {
		t.Fatal(err)
	}

	removeAbandonedBackupUploads(node)

	for _, name := range append(keep, ".offhost-123", ".partial-456") {
		if _, err := os.Lstat(filepath.Join(directory, name)); err != nil {
			t.Error(err)
		}
	}

	if _, err := os.Stat(filepath.Join(external, backupUploadPrefix+"789")); err != nil {
		t.Fatal("cleanup followed a backups symlink", err)
	}
}

func TestJobBackupCapacityAndReplay(t *testing.T) {
	m, d, data := backupCapacityFixture(t)
	work := localTransfer{ArchiveName: "full-transfer.tar.gz"}
	work.ID = "incoming"
	work.Size = int64(len(data))

	work.Digest = fmt.Sprintf("%x", sha256.Sum256(data))
	if err := os.WriteFile(m.transferArchive(d.ServerID, work.ID), data, 0600); err != nil {
		t.Fatal(err)
	}

	other := filepath.Join(m.root(d.ServerID), "backups", "full-other.tar.gz")
	if err := os.WriteFile(other, data, 0600); err != nil {
		t.Fatal(err)
	}

	requireBackupCapacityError(t, m.publishJobBackup(t.Context(), d, &work))

	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}

	if err := m.publishJobBackup(t.Context(), d, &work); err != nil {
		t.Fatal(err)
	}

	if err := m.publishJobBackup(t.Context(), d, &work); err != nil {
		t.Fatal("published retry should not consume a slot", err)
	}
}

func TestBackupCapacitySharedByCreationAndUploads(t *testing.T) {
	m, d, data := backupCapacityFixture(t)
	call := func(q model.FileRequest) (model.FileResult, error) {
		q.ServerID = d.ServerID
		return m.Files(t.Context(), d, q)
	}
	name := model.BackupModeFull.ArchiveName("last-slot")

	started, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Path: name, Size: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}

	_, err = call(model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Path: model.BackupModeFull.ArchiveName("overflow"), Size: int64(len(data))})
	requireBackupCapacityError(t, err)

	entry, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	requireBackupCapacityError(t, m.createBackup(t.Context(), d, "manual", entry, model.BackupOptions{Mode: model.BackupModeFull}))

	listed, err := call(model.FileRequest{Operation: model.FileOperationBackupList})
	if err != nil || len(listed.Entries) != backupArchiveLimit-1 {
		t.Fatalf("pending upload changed completed listing: %d %v", len(listed.Entries), err)
	}

	if _, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadCancel, Path: name, UploadID: started.UploadID}); err != nil {
		t.Fatal(err)
	}

	if err := m.createBackup(t.Context(), d, "manual", entry, model.BackupOptions{Mode: model.BackupModeFull}); err != nil {
		t.Fatal("cancelled upload did not release capacity", err)
	}

	_, err = call(model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Path: name, Size: int64(len(data))})
	requireBackupCapacityError(t, err)

	if _, err := call(model.FileRequest{Operation: model.FileOperationBackupDelete, Path: "full-fixture-0000.tar.gz"}); err != nil {
		t.Fatal(err)
	}

	started, err = call(model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Path: name, Size: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadChunk, Path: name, UploadID: started.UploadID, Data: data}); err != nil {
		t.Fatal(err)
	}

	if _, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadCommit, Path: name, UploadID: started.UploadID}); err != nil {
		t.Fatal("reserved upload could not publish at capacity", err)
	}

	listed, err = call(model.FileRequest{Operation: model.FileOperationBackupList})
	if err != nil || len(listed.Entries) != backupArchiveLimit {
		t.Fatalf("full backup catalog became unreadable: %d %v", len(listed.Entries), err)
	}
}

func TestBackupUploadRechecksCapacityBeforePublication(t *testing.T) {
	m, d, data := backupCapacityFixture(t)
	call := func(q model.FileRequest) (model.FileResult, error) {
		q.ServerID = d.ServerID
		return m.Files(t.Context(), d, q)
	}
	name := model.BackupModeFull.ArchiveName("last-slot")

	started, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Path: name, Size: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadChunk, Path: name, UploadID: started.UploadID, Data: data}); err != nil {
		t.Fatal(err)
	}

	directory := filepath.Join(m.root(d.ServerID), "backups")
	destination := filepath.Join(directory, name)

	extra := filepath.Join(directory, "full-external.tar.gz")
	if err := os.WriteFile(extra, data, 0600); err != nil {
		t.Fatal(err)
	}

	commit := func() error {
		_, err := call(model.FileRequest{Operation: model.FileOperationBackupUploadCommit, Path: name, UploadID: started.UploadID})
		return err
	}
	requireBackupCapacityError(t, commit())

	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("overflow archive was published", err)
	}

	listed, err := call(model.FileRequest{Operation: model.FileOperationBackupList})
	if err != nil || len(listed.Entries) != backupArchiveLimit {
		t.Fatalf("staging file made the full catalog unreadable: %d %v", len(listed.Entries), err)
	}

	stages, err := filepath.Glob(filepath.Join(directory, backupUploadPrefix+"*"))
	if err != nil || len(stages) != 1 {
		t.Fatal("expected a single pending upload", stages, err)
	}

	stage := stages[0]
	checkConflict := func(err error) {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}

		before, err := os.Lstat(destination)
		if err != nil {
			t.Fatal(err)
		}

		var failure *model.FileError
		if err := commit(); !errors.As(err, &failure) || failure.Code != model.FileConflict {
			t.Errorf("expected conflict for unrelated link, got %v", err)
		}

		if after, err := os.Lstat(destination); err != nil || !os.SameFile(before, after) {
			t.Fatal("commit replaced an unrelated entry", err)
		}

		if err := os.Remove(destination); err != nil {
			t.Fatal(err)
		}
	}
	checkConflict(os.Link(extra, destination))
	checkConflict(os.Symlink(stage, destination))

	// PublishNoReplace linked the archive but failed to sync its directory.
	if err := os.Link(stage, destination); err != nil {
		t.Fatal(err)
	}

	requireBackupCapacityError(t, commit())

	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}

	if err := commit(); err != nil {
		t.Fatal("retry counted the published hardlink twice", err)
	}

	if _, err := os.Lstat(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retry retained upload stage", err)
	}

	if _, err := os.Stat(destination); err != nil {
		t.Fatal(err)
	}
}
