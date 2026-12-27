package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"syscall"

	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

// backupFiles lists immutable archives and reads bounded chunks over the file protocol.
func (m *Manager) backupFiles(ctx context.Context, d model.Deployment, q model.FileRequest) (model.FileResult, error) {
	result := model.FileResult{ServerID: q.ServerID, Path: q.Path}
	if !utils.IsValidResourceID(q.ServerID) || q.ServerID != d.ServerID || q.Offset < 0 {
		return result, fileFailure(model.FileInvalid, "Invalid backup request.")
	}

	if err := ctx.Err(); err != nil {
		return result, err
	}

	// Backup custody can outlive a deployment. In that case only inspect the
	// archives; do not run game-directory recovery on unowned restore stages.
	load := m.load
	if d.Configuration.SparkID == "" {
		load = m.loadState
	}

	e, err := load(q.ServerID)
	if err != nil {
		return result, fileFailure(model.FileIO, "Backup storage unavailable.")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.Status.Busy {
		return result, fileFailure(model.FileBusy, "Wait for the current server operation to finish.")
	}

	if q.Operation.IsBackupUpload() {
		return m.uploadBackup(ctx, e, q)
	}

	if q.Operation != model.FileOperationBackupList && q.Operation != model.FileOperationBackupRead && q.Operation != model.FileOperationBackupDelete {
		return result, fileFailure(model.FileInvalid, "Invalid backup request.")
	}

	if q.Operation == model.FileOperationBackupDelete {
		if transfer, err := m.localTransfer(q.ServerID); err != nil || (transfer != nil && !transfer.allowsOperations()) {
			return result, fileFailure(model.FileBusy, "Finish the Spark transfer before deleting backups.")
		}
	}

	root, err := os.OpenRoot(filepath.Join(m.root(q.ServerID), "backups"))
	if errors.Is(err, os.ErrNotExist) && q.Operation == model.FileOperationBackupList {
		return result, nil
	}

	if err != nil {
		return result, fileFailure(model.FileNotFound, "Backup not found.")
	}

	defer func() { _ = root.Close() }()

	if q.Operation == model.FileOperationBackupList {
		entries, err := backupDirectoryEntries(root)
		if err != nil {
			return result, err
		}

		for _, item := range entries {
			if isBackupStage(item) {
				continue
			}

			info, err := item.Info()
			if err != nil {
				return result, fileFailure(model.FileIO, "Could not inspect backup.")
			}

			if backupName(item.Name()) && info.Mode().IsRegular() {
				input, err := root.OpenFile(item.Name(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
				if err != nil {
					return result, err
				}

				manifest, err := readBackupManifest(input)
				_ = input.Close()

				if err != nil {
					manifest = backupManifest{BackupOptions: model.BackupOptions{Mode: model.BackupModeFull}}
				}

				result.Entries = append(result.Entries, model.FileEntry{Portable: manifest.Format == backuparchive.Format, BackupMode: manifest.Mode, Name: item.Name(), Kind: model.FileKindFile, Size: info.Size(), ModifiedAt: info.ModTime().UTC()})
			}
		}

		sort.Slice(result.Entries, func(i, j int) bool { return result.Entries[i].ModifiedAt.After(result.Entries[j].ModifiedAt) })

		return result, nil
	}

	if !backupName(q.Path) {
		return result, fileFailure(model.FileInvalid, "Invalid backup name.")
	}

	if q.Operation == model.FileOperationBackupDelete {
		info, err := root.Lstat(q.Path)
		if errors.Is(err, os.ErrNotExist) {
			return result, nil
		}

		if err != nil || !info.Mode().IsRegular() {
			return result, fileFailure(model.FileInvalid, "Select a regular backup archive.")
		}

		if err := root.Remove(q.Path); err != nil {
			return result, fileFailure(model.FileIO, "Could not delete backup.")
		}

		if err := syncBackupDirectory(filepath.Join(m.root(q.ServerID), "backups")); err != nil {
			return result, fileFailure(model.FileIO, "Could not synchronize backup deletion.")
		}

		return result, nil
	}

	file, err := root.OpenFile(q.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return result, fileFailure(model.FileNotFound, "Backup not found.")
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || q.Offset > info.Size() {
		return result, fileFailure(model.FileInvalid, "Invalid backup or offset.")
	}

	result.Size = info.Size()

	result.Data = make([]byte, min(int64(model.FileLimit), info.Size()-q.Offset))
	if n, err := file.ReadAt(result.Data, q.Offset); err != nil || n != len(result.Data) {
		return result, fileFailure(model.FileIO, "Could not read backup.")
	}

	return result, nil
}
