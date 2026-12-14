//go:build !production

package devspark

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"slices"
	"testing"

	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

func uploadFileOp(t *testing.T, r *Runtime, op model.FileOperation, q model.FileRequest) model.FileResult {
	t.Helper()

	return fileOn(t, r, "spark", op, q)
}
func fileOn(t *testing.T, r *Runtime, spark string, op model.FileOperation, q model.FileRequest) model.FileResult {
	t.Helper()

	if op == model.FileOperationReadChunk && q.Revision == "" {
		q.Revision = fileOn(t, r, spark, model.FileOperationStat, model.FileRequest{ServerID: q.ServerID, Path: q.Path}).Revision
	}

	q.Operation = op

	result, err := r.Files(t.Context(), spark, q)
	if err != nil {
		t.Fatalf("%s %s/%s: %v", op, q.ServerID, q.Path, err)
	}

	return result
}

func stageGameFile(t *testing.T, r *Runtime, server, name, firstChunk string, size int64) model.FileRequest {
	t.Helper()

	begin := model.FileRequest{ServerID: server, Path: name, Revision: "absent", Size: size}
	handle := uploadFileOp(t, r, model.FileOperationUploadBegin, begin).UploadID
	q := model.FileRequest{ServerID: server, Path: name, UploadID: handle, Data: []byte(firstChunk)}
	uploadFileOp(t, r, model.FileOperationUploadChunk, q)
	q.Data = nil

	return q
}

func TestDuplicateAttachmentPreservesActiveUpload(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))
	q := stageGameFile(t, r, "game", "save.dat", "saved", 5)

	if other, err := Open(t.Context(), r.db, r.opts); err == nil {
		other.Close()
		t.Fatal("second runtime attached to a live node tree")
	} else if !errors.Is(err, devfixture.ErrWorldInUse) {
		t.Fatalf("duplicate attachment: %v", err)
	}

	uploadFileOp(t, r, model.FileOperationUploadCommit, q)
	next := reopenRuntime(t, r)

	got := uploadFileOp(t, next, model.FileOperationRead, model.FileRequest{ServerID: "game", Path: "save.dat"})
	if string(got.Data) != "saved" {
		t.Fatalf("reopened game file: %q", got.Data)
	}
}

func TestGameUploadAfterVolumeChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action model.ServerAction
		mode   model.ReinstallMode
	}{
		{"clean reinstall", model.ServerActionReinstall, model.ReinstallClean},
		{"keep reinstall", model.ServerActionReinstall, model.ReinstallKeep},
		{"full restore", model.ServerActionRestore, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTestRuntime(t)
			install(t, r, deployment("spark", "game"))

			// Use separate handles so both the chunk and the commit would be valid
			// if the original volume still owned them.
			partial := stageGameFile(t, r, "game", "partial.cfg", "a", 2)
			complete := stageGameFile(t, r, "game", "complete.cfg", "old", 3)
			partial.Offset, partial.Data = 1, []byte("b")

			if tc.action == model.ServerActionRestore {
				backup := model.RuntimeRequest{ServerID: "game", Action: model.ServerActionBackup, OperationID: "snapshot", BackupOptions: model.BackupOptions{Mode: model.BackupModeFull}}
				if _, err := r.Action(t.Context(), "spark", backup); err != nil {
					t.Fatal(err)
				}

				awaitSuccess(t, r, "spark", "game")
				got := uploadFileOp(t, r, model.FileOperationBackupRead, model.FileRequest{ServerID: "game", Path: model.BackupModeFull.ArchiveName(backup.OperationID)})

				z, err := gzip.NewReader(bytes.NewReader(got.Data))
				if err != nil {
					t.Fatal(err)
				}

				tr := tar.NewReader(z)
				for {
					h, err := tr.Next()
					if errors.Is(err, io.EOF) {
						break
					}

					if err != nil {
						t.Fatal(err)
					}

					if !slices.Contains([]string{"server.jar", model.BackupMetadataName}, h.Name) {
						t.Fatalf("backup contains unpublished game data: %s", h.Name)
					}
				}

				if err := z.Close(); err != nil {
					t.Fatal(err)
				}

				lifecycleAction(t, r, tc.action, "restore", model.BackupModeFull.ArchiveName(backup.OperationID))
				awaitSuccess(t, r, "spark", "game")
			} else {
				lifecycleAction(t, r, tc.action, "reinstall", string(tc.mode))
				completeInstall(t, r)
			}

			if tc.mode == model.ReinstallKeep {
				uploadFileOp(t, r, model.FileOperationUploadChunk, partial)

				for _, file := range []struct {
					request model.FileRequest
					want    string
				}{{partial, "ab"}, {complete, "old"}} {
					q := model.FileRequest{ServerID: "game", Path: file.request.Path, UploadID: file.request.UploadID}
					uploadFileOp(t, r, model.FileOperationUploadCommit, q)

					if got := uploadFileOp(t, r, model.FileOperationRead, model.FileRequest{ServerID: "game", Path: q.Path}); string(got.Data) != file.want {
						t.Errorf("%s: got %q, want %q", q.Path, got.Data, file.want)
					}
				}

				return
			}

			partial.Operation, complete.Operation = model.FileOperationUploadChunk, model.FileOperationUploadCommit
			for _, q := range []model.FileRequest{partial, complete} {
				var fileErr *model.FileError
				if _, err := r.Files(t.Context(), "spark", q); !errors.As(err, &fileErr) || fileErr.Code != model.FileNotFound {
					t.Errorf("%s stale handle for %s: got %v, want file not found", q.Operation, q.Path, err)
				}

				_, err := r.Files(t.Context(), "spark", model.FileRequest{ServerID: "game", Path: q.Path, Operation: model.FileOperationRead})
				if !errors.As(err, &fileErr) || fileErr.Code != model.FileNotFound {
					t.Errorf("read stale destination %s: got %v, want file not found", q.Path, err)
				}
			}
		})
	}
}

func TestCleanReinstallPreservesIndependentUploads(t *testing.T) {
	r := newTestRuntime(t)
	for _, server := range []string{"game", "other"} {
		install(t, r, deployment("spark", server))
	}

	other := stageGameFile(t, r, "other", "save.cfg", "survivor", 8)

	// Split a real portable archive across the reinstall, so a successful
	// import proves the backup handle retained its already staged bytes.
	ember := model.Ember{Schema: 1, ID: "test-game", Name: "Test game", Images: map[string]string{"default": "alpine:latest"}, Startup: "./server", User: "1000:1000", WorkDir: "/home/container"}
	definition := &model.BackupDefinition{Ember: ember, Configuration: model.ServerConfiguration{Name: "Source", EmberID: ember.ID, Image: "alpine:latest", CPULimit: 1, MemoryMB: 1024}}

	backup := model.RuntimeRequest{ServerID: "game", Action: model.ServerActionBackup, OperationID: "source", BackupOptions: model.BackupOptions{Mode: model.BackupModeFull, Definition: definition}}
	if _, err := r.Action(t.Context(), "spark", backup); err != nil {
		t.Fatal(err)
	}

	awaitSuccess(t, r, "spark", "game")

	data := uploadFileOp(t, r, model.FileOperationBackupRead, model.FileRequest{ServerID: "game", Path: model.BackupModeFull.ArchiveName(backup.OperationID)}).Data
	// A different, valid gzip modification time distinguishes retaining the
	// original stream from unpacking and re-encoding the same tar members.
	data[4] ^= 0x42
	begin := model.FileRequest{ServerID: "game", Path: model.BackupModeFull.ArchiveName("import"), Size: int64(len(data))}
	handle := uploadFileOp(t, r, model.FileOperationBackupUploadBegin, begin).UploadID
	mid := len(data) / 2
	q := model.FileRequest{ServerID: "game", Path: begin.Path, UploadID: handle, Data: data[:mid]}
	uploadFileOp(t, r, model.FileOperationBackupUploadChunk, q)

	lifecycleAction(t, r, model.ServerActionReinstall, "clean", string(model.ReinstallClean))
	completeInstall(t, r)
	uploadFileOp(t, r, model.FileOperationUploadCommit, other)

	if got := uploadFileOp(t, r, model.FileOperationRead, model.FileRequest{ServerID: other.ServerID, Path: other.Path}); string(got.Data) != "survivor" {
		t.Errorf("other server's upload: got %q, want survivor", got.Data)
	}

	q.Offset, q.Data = int64(mid), data[mid:]
	uploadFileOp(t, r, model.FileOperationBackupUploadChunk, q)
	uploadFileOp(t, r, model.FileOperationBackupUploadCommit, model.FileRequest{ServerID: "game", Path: q.Path, UploadID: handle})

	if got := uploadFileOp(t, r, model.FileOperationBackupRead, model.FileRequest{ServerID: "game", Path: q.Path}); !bytes.Equal(got.Data, data) {
		t.Error("imported backup differs from the staged archive")
	}
}

func TestUploadedBinaryVolumeRoundTrip(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))

	payloads := map[string]string{"level.dat": "\x1f\x8b\xff\x00", "literal.txt": "\x00archive:YWJj"}
	for name, contents := range payloads {
		q := stageGameFile(t, r, "game", name, contents, int64(len(contents)))
		uploadFileOp(t, r, model.FileOperationUploadCommit, q)
	}

	lifecycleAction(t, r, model.ServerActionBackup, "binary", "")
	awaitSuccess(t, r, "spark", "game")

	for name := range payloads {
		uploadFileOp(t, r, model.FileOperationDelete, model.FileRequest{ServerID: "game", Path: name})
	}

	lifecycleAction(t, r, model.ServerActionRestore, "restore", model.BackupModeFull.ArchiveName("binary"))
	awaitSuccess(t, r, "spark", "game")
	r = reopenRuntime(t, r)

	for name, want := range payloads {
		got := uploadFileOp(t, r, model.FileOperationReadChunk, model.FileRequest{ServerID: "game", Path: name})
		if string(got.Data) != want || got.Revision == "" {
			t.Errorf("%s after backup and restore = %x (%s), want %x", name, got.Data, got.Revision, want)
		}
	}
}
