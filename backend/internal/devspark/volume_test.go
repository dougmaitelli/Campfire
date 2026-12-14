//go:build !production

package devspark

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"testing"

	"campfire/internal/shared/model"
)

func TestVolumeAdmission(t *testing.T) {
	r := newTestRuntime(t)
	d := deployment("spark", "game")
	deploy(t, r, d)

	reject := func(op model.FileOperation, path string, want model.FileErrorCode) {
		t.Helper()
		_, err := r.Files(t.Context(), "spark", model.FileRequest{ServerID: "game", Operation: op, Path: path, Revision: "absent"})

		var fe *model.FileError
		if !errors.As(err, &fe) || fe.Code != want {
			t.Fatalf("%s: got %v, want %s", op, err, want)
		}
	}
	reject(model.FileOperationList, ".", model.FileNotFound)
	reject(model.FileOperationUploadBegin, "custom.cfg", model.FileNotFound)
	r.HoldNextInstall("game")
	lifecycleAction(t, r, model.ServerActionInstall, "held", "")
	awaitInstallerOutput(t, r)

	for _, op := range []model.FileOperation{model.FileOperationList, model.FileOperationDiskUsage, model.FileOperationBackupList} {
		reject(op, ".", model.FileBusy)
	}

	reject(model.FileOperationUploadBegin, "custom.cfg", model.FileBusy)
	lifecycleAction(t, r, model.ServerActionKill, "cancel", "")
	awaitIdle(t, r, "spark", "game")
	uploadFileOp(t, r, model.FileOperationList, model.FileRequest{ServerID: "game", Path: "."})
}
func TestSavedataRestorePreservesUnselectedFiles(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))

	file := func(op model.FileOperation, path string) model.FileResult {
		t.Helper()
		return uploadFileOp(t, r, op, model.FileRequest{ServerID: "game", Path: path})
	}
	file(model.FileOperationMkdir, "world")

	write := func(path, data string) {
		t.Helper()
		q := stageGameFile(t, r, "game", path, data, int64(len(data)))
		uploadFileOp(t, r, model.FileOperationUploadCommit, q)
	}
	write("world/save", "snapshot")
	uploadFileOp(t, r, model.FileOperationChmod, model.FileRequest{ServerID: "game", Path: "world/save", Mode: 0651})
	action(t, r, "spark", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionBackup, OperationID: "savedata", BackupOptions: model.BackupOptions{Mode: model.BackupModeSavedata, Paths: []model.SavedataPath{{Path: "world", Required: true}}}})
	awaitSuccess(t, r, "spark", "game")

	archive := file(model.FileOperationBackupRead, model.BackupModeSavedata.ArchiveName("savedata"))

	gz, err := gzip.NewReader(bytes.NewReader(archive.Data))
	if err != nil {
		t.Fatal(err)
	}

	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err != nil {
			t.Fatalf("missing save in archive: %v", err)
		}

		if header.Name == "world/save" {
			if header.Mode != 0651 {
				t.Fatalf("archived save mode %#o, want 0651", header.Mode)
			}

			break
		}
	}

	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	file(model.FileOperationDelete, "world/save")
	write("world/new", "obsolete")
	write("settings.cfg", "keep")
	lifecycleAction(t, r, model.ServerActionRestore, "restore", model.BackupModeSavedata.ArchiveName("savedata"))
	awaitSuccess(t, r, "spark", "game")

	if got := file(model.FileOperationRead, "world/save"); string(got.Data) != "snapshot" {
		t.Fatalf("restored: %q", got.Data)
	}

	if got := file(model.FileOperationRead, "settings.cfg"); string(got.Data) != "keep" {
		t.Fatalf("unselected file: %q", got.Data)
	}

	if got := file(model.FileOperationList, "world"); len(got.Entries) != 1 || got.Entries[0].Name != "save" {
		t.Fatalf("world not replaced: %+v", got.Entries)
	}
}

func TestReinstallHonorsCleanAndKeep(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))
	q := stageGameFile(t, r, "game", "custom.cfg", "keep", 4)
	uploadFileOp(t, r, model.FileOperationUploadCommit, q)
	uploadFileOp(t, r, model.FileOperationChmod, model.FileRequest{ServerID: "game", Path: "custom.cfg", Mode: 0640})

	for _, operation := range []struct {
		action model.ServerAction
		mode   string
	}{{model.ServerActionUpdate, ""}, {model.ServerActionReinstall, "keep"}} {
		lifecycleAction(t, r, operation.action, string(operation.action), operation.mode)
		completeInstall(t, r)

		if got := uploadFileOp(t, r, model.FileOperationRead, model.FileRequest{ServerID: "game", Path: "custom.cfg"}); string(got.Data) != "keep" {
			t.Fatal("operation lost customized file", operation)
		}

		if got := uploadFileOp(t, r, model.FileOperationStat, model.FileRequest{ServerID: "game", Path: "custom.cfg"}); len(got.Entries) != 1 || got.Entries[0].Mode != 0640 {
			t.Fatal("operation changed permissions", operation, got)
		}
	}

	lifecycleAction(t, r, model.ServerActionReinstall, "clean", "clean")
	completeInstall(t, r)

	var missing *model.FileError
	if _, err := r.Files(t.Context(), "spark", model.FileRequest{ServerID: "game", Operation: model.FileOperationStat, Path: "custom.cfg"}); !errors.As(err, &missing) || missing.Code != model.FileNotFound {
		t.Fatalf("clean reinstall retained custom file: %v", err)
	}

	if got := uploadFileOp(t, r, model.FileOperationRead, model.FileRequest{ServerID: "game", Path: "server.jar"}); string(got.Data) != "installed" {
		t.Fatalf("clean reinstall did not restore installed files: %q", got.Data)
	}
}
