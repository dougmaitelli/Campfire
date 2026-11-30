package runtime

import (
	"context"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops"
)

// Files applies runtime lifecycle/transfer/quota policy before dispatching to
// fileops, which owns filesystem implementation and file-operation state.
func (m *Manager) Files(ctx context.Context, d model.Deployment, q model.FileRequest) (model.FileResult, error) {
	if q.Operation.IsBackup() {
		return m.backupFiles(ctx, d, q)
	}

	if err := ctx.Err(); err != nil {
		return model.FileResult{}, err
	}

	if q.ServerID != d.ServerID {
		return model.FileResult{}, fileFailure(model.FileInvalid, "Invalid file request.")
	}

	e, err := m.load(q.ServerID)
	if err != nil {
		return model.FileResult{}, fileFailure(model.FileIO, "Runtime unavailable.")
	}

	if q.Operation == model.FileOperationSearch {
		return m.searchFiles(ctx, d, e, q)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.Status.FileSystemBusy && !q.Operation.IsFileControl() {
		return model.FileResult{}, fileFailure(model.FileBusy, "Wait for the current server operation to finish.")
	}

	mutate := q.Operation != model.FileOperationList && q.Operation != model.FileOperationRead && q.Operation != model.FileOperationStat && q.Operation != model.FileOperationReadChunk && q.Operation != model.FileOperationUploadCancel && !q.Operation.IsFileControl()
	if mutate {
		if transfer, err := m.localTransfer(q.ServerID); err != nil || transfer != nil && !transfer.allowsOperations() {
			return model.FileResult{}, fileFailure(model.FileBusy, "Server files are locked for a Spark transfer.")
		}
	}

	volume, err := m.volume(q.ServerID)
	if err != nil {
		return model.FileResult{}, fileFailure(model.FileIO, "Game data unavailable.")
	}

	// Upload begin reconciles the kernel limit. Recheck on a later chunk only
	// when the allocation changed; SFTP can send thousands of small packets.
	upload := q.Operation.IsUpload()
	if q.Operation == model.FileOperationUploadChunk || q.Operation == model.FileOperationUploadCommit {
		upload = e.uploadQuotaMB == nil || *e.uploadQuotaMB != d.Configuration.DiskMB
	}

	if mutate && (q.Operation == model.FileOperationWrite || q.Operation == model.FileOperationMkdir || upload || q.Operation.IsArchive() || q.Operation == model.FileOperationCompressStart) {
		if err := m.resizeMountedQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
			e.uploadQuotaMB = nil
			return model.FileResult{}, fileFailure(model.FileLimitExceeded, err.Error())
		}

		e.uploadQuotaMB = new(d.Configuration.DiskMB)
	}

	if e.files == nil {
		e.files = &fileops.State{}
	}

	return m.fileOperations.Files(ctx, d, volume, e.files, q)
}

// SupportsRecursivePermissions reports availability in the running Spark process.
func (*Manager) SupportsRecursivePermissions() bool { return fileops.SupportsRecursivePermissions() }

// Register the scan under the same lock used for lifecycle and transfer admission,
// then release it before touching directories. Ordinary file changes may race
// the scan; matches are revalidated by the normal listing when revealed.
func (m *Manager) searchFiles(ctx context.Context, d model.Deployment, e *entry, q model.FileRequest) (model.FileResult, error) {
	e.mu.Lock()
	if e.searching || e.Status.FileSystemBusy {
		e.mu.Unlock()
		return model.FileResult{}, fileFailure(model.FileBusy, "Wait for the current file operation to finish.")
	}

	if transfer, err := m.localTransfer(q.ServerID); err != nil || transfer != nil && !transfer.allowsOperations() {
		e.mu.Unlock()
		return model.FileResult{}, fileFailure(model.FileBusy, "Server files are locked for a Spark transfer.")
	}

	e.searching = true

	e.mu.Unlock()
	defer func() { e.mu.Lock(); e.searching = false; e.mu.Unlock() }()

	volume, err := m.volume(q.ServerID)
	if err != nil {
		return model.FileResult{}, fileFailure(model.FileIO, "Game data unavailable.")
	}

	return m.fileOperations.Files(ctx, d, volume, nil, q)
}

// Other runtime domains (backups, configuration and server transfers) use the
// same filesystem primitives. These aliases contain no duplicate implementation.
var (
	fileFailure   = fileops.Failure
	filePath      = fileops.ValidPath
	containedPath = fileops.ContainedPath
	importedMode  = fileops.ImportedMode
)
