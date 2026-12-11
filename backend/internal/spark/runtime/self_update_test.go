package runtime

import (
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
