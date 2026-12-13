package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

func TestSelfUpdateRejectsActiveWorkAndTransferFences(t *testing.T) {
	manager := New(t.Context(), t.TempDir())
	t.Cleanup(manager.Close)

	if err := manager.CanUpdate(); err != nil {
		t.Fatal(err)
	}

	manager.entries["server"] = &entry{Status: model.RuntimeStatus{Busy: true}}
	if err := manager.CanUpdate(); err == nil {
		t.Fatal("busy operation allowed an update")
	}

	manager.entries["server"].Status.Busy = false
	if err := manager.saveTransfer(&localTransfer{JobResult: model.JobResult{ID: "transfer", ServerID: "server", State: "ready"}, Role: "source"}); err != nil {
		t.Fatal(err)
	}

	if err := manager.CanUpdate(); err == nil {
		t.Fatal("active transfer fence allowed an update")
	}
}

func TestDiscardClosesCopyUploadsOnlyOnce(t *testing.T) {
	m, d := fileTestManager(t)

	const id = "copy"
	// A published, not-yet-activated copy permits uploads on the receiver.
	if err := m.saveTransfer(&localTransfer{
		JobResult:     model.JobResult{ID: id, ServerID: d.ServerID, State: model.JobStatePublished},
		Role:          model.JobTarget,
		ArchiveFormat: "backup",
		ArchiveName:   model.BackupModeFull.ArchiveName(id),
	}); err != nil {
		t.Fatal(err)
	}

	call := func(q model.FileRequest) model.FileResult {
		t.Helper()

		q.ServerID = d.ServerID

		result, err := m.Files(t.Context(), d, q)
		if err != nil {
			t.Fatal(err)
		}

		return result
	}
	discard := func() {
		t.Helper()

		result, err := m.Job(t.Context(), d, model.JobRequest{ID: id, ServerID: d.ServerID, Operation: model.JobOperationDiscard})
		if err != nil || result.State != model.JobStateDiscarded {
			t.Fatalf("discard: %+v, %v", result, err)
		}
	}

	call(model.FileRequest{Operation: model.FileOperationUploadBegin, Path: "pending", Size: 1, Revision: "absent"})
	backup := model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Path: model.BackupModeFull.ArchiveName("pending"), Size: 1}
	call(backup)
	discard()

	if err := m.CanUpdate(); err != nil {
		t.Fatal("discarded uploads blocked update:", err)
	}

	// A replay acknowledges the tombstone, not another retirement.
	backup.UploadID = call(backup).UploadID

	discard()

	backup.Operation, backup.Data = model.FileOperationBackupUploadChunk, []byte("x")
	call(backup)
}

func TestUpdateAdmissionAfterGameVolumeChange(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		action        model.ServerAction
		retired       bool
		reject        bool
	}{
		{"clean reinstall", string(model.ReinstallClean), model.ServerActionReinstall, true, false},
		{"keep reinstall", string(model.ReinstallKeep), model.ServerActionReinstall, false, false},
		{"full restore", "full-snapshot.tar.gz", model.ServerActionRestore, true, false},
		{"rejected restore", "full-snapshot.tar.gz", model.ServerActionRestore, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, d := fileTestManager(t)
			m.Ownership = func(string, string) error { return nil }

			if s := awaitOperation(t, m, d, "install", "install"); s.Error != "" {
				t.Fatal(s.Error)
			}

			if tc.action == model.ServerActionRestore {
				if s := awaitOperation(t, m, d, "backup", "snapshot"); s.Error != "" {
					t.Fatal(s.Error)
				}
			}

			call := func(q model.FileRequest) model.FileResult {
				t.Helper()

				q.ServerID = d.ServerID

				r, err := m.Files(t.Context(), d, q)
				if err != nil {
					t.Fatalf("%s %s: %v", q.Operation, q.Path, err)
				}

				return r
			}

			game := model.FileRequest{Operation: model.FileOperationUploadBegin, Path: "pending", Revision: "absent", Size: 1}
			game.UploadID = call(game).UploadID
			game.Operation, game.Data = model.FileOperationUploadChunk, []byte("g")
			call(game)

			backup := model.FileRequest{Operation: model.FileOperationBackupUploadBegin, Path: "full-pending.tar.gz", Size: 2}
			backup.UploadID = call(backup).UploadID
			backup.Operation, backup.Data = model.FileOperationBackupUploadChunk, []byte("a")
			call(backup)

			if tc.reject {
				m.Ownership = func(string, string) error { return errors.New("refused staged ownership") }
			}

			status := awaitRequest(t, m, d, model.RuntimeRequest{ServerID: d.ServerID, Action: tc.action, OperationID: "replace", Content: tc.content})
			if (status.Error != "") != tc.reject {
				t.Fatalf("unexpected operation result: %+v", status)
			}

			if err := m.CanUpdate(); err == nil {
				t.Fatal("update admitted despite pending backup upload")
			}

			backup.Offset, backup.Data = 1, []byte("b")
			call(backup)

			backup.Operation = model.FileOperationBackupUploadCancel
			call(backup)

			// Do not probe or cancel a stale game handle before this check:
			// update must not depend on another client, scan, or idle expiry.
			if !tc.retired {
				if err := m.CanUpdate(); err == nil {
					t.Fatal("retained game upload did not block update")
				}

				game.Operation, game.Data = model.FileOperationUploadCommit, nil
				call(game)

				if got := call(model.FileRequest{Operation: model.FileOperationRead, Path: game.Path}); string(got.Data) != "g" {
					t.Fatalf("retained upload published %q", got.Data)
				}
			}

			if err := m.CanUpdate(); err != nil {
				t.Fatal("no live upload should block update:", err)
			}
		})
	}
}

func TestSelfUpdateAfterBackupUploadCancelOrExpiry(t *testing.T) {
	for _, end := range []string{"cancel", "expire"} {
		t.Run(end, func(t *testing.T) {
			m, d := fileTestManager(t)
			request := model.FileRequest{ServerID: d.ServerID, Operation: model.FileOperationBackupUploadBegin, Path: model.BackupModeFull.ArchiveName("partial"), Size: 1}

			start, err := m.Files(t.Context(), d, request)
			if err != nil {
				t.Fatal(err)
			}

			if err := m.CanUpdate(); err == nil {
				t.Fatal("open backup upload did not block update")
			}

			if end == "cancel" {
				request.Operation, request.UploadID = model.FileOperationBackupUploadCancel, start.UploadID
				if _, err := m.Files(t.Context(), d, request); err != nil {
					t.Fatal(err)
				}
			} else {
				// Leave the upload untouched until the next update request.
				e, err := m.load(d.ServerID)
				if err != nil {
					t.Fatal(err)
				}

				e.mu.Lock()
				e.backupUploads[start.UploadID].touched = time.Now().Add(-time.Hour)
				e.mu.Unlock()
			}

			if err := m.CanUpdate(); err != nil {
				t.Fatal("inactive backup upload still blocks update:", err)
			}

			files, err := os.ReadDir(filepath.Join(m.root(d.ServerID), "backups"))
			if err != nil || len(files) != 0 {
				t.Fatalf("inactive backup upload left staging data: %v, %v", files, err)
			}
		})
	}
}
