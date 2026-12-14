package runtime

import (
	"context"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops"
)

// Files applies runtime lifecycle/transfer/quota policy before dispatching to
// fileops, which owns filesystem implementation and file-operation state.
func (m *Manager) Files(ctx context.Context, d model.Deployment, q model.FileRequest) (model.FileResult, error) {
	if q.Execution() == model.FileUnclassified {
		return model.FileResult{}, fileFailure(model.FileInvalid, "Unsupported file operation.")
	}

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

	if q.Operation == model.FileOperationDiskUsage {
		e.mu.Lock()
		err := m.scanAdmission(q.ServerID, e)
		e.mu.Unlock()

		if err != nil {
			return model.FileResult{}, err
		}

		return m.folderSizes.Measure(ctx, q, func() (model.FileResult, error) { return m.measureFolders(ctx, d, e, q) })
	}

	if q.Operation.IsReadScan() {
		return m.scanFiles(ctx, d, e, q)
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
	upload := q.Operation == model.FileOperationUploadBegin
	if q.Operation == model.FileOperationUploadChunk || q.Operation == model.FileOperationUploadCommit {
		upload = e.uploadQuotaMB == nil || *e.uploadQuotaMB != d.Configuration.DiskMB
	}

	if mutate && (q.Operation == model.FileOperationWrite || q.Operation == model.FileOperationMkdir || q.Operation == model.FileOperationCopy || upload || q.Operation.IsArchive() || q.Operation == model.FileOperationCompressStart) {
		if err := m.resizeMountedQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
			e.uploadQuotaMB = nil
			return model.FileResult{}, fileFailure(model.FileLimitExceeded, err.Error())
		}

		e.uploadQuotaMB = new(d.Configuration.DiskMB)
	}

	if e.files == nil {
		e.files = &fileops.State{}
	}

	result, err := m.fileOperations.Files(ctx, d, volume, e.files, q)
	m.folderSizes.After(q, &result, err)

	return result, err
}

// SupportsRecursivePermissions reports availability in the running Spark process.
func (m *Manager) SupportsRecursivePermissions() bool {
	return fileops.SupportsRecursivePermissions(m.Directory)
}

// Register the scan under the same lock used for lifecycle and transfer admission,
// then release it before touching directories. Ordinary file changes may race
// the scan; matches are revalidated by the normal listing when revealed.
func (m *Manager) scanFiles(ctx context.Context, d model.Deployment, e *entry, q model.FileRequest) (model.FileResult, error) {
	e.mu.Lock()

	if e.searching {
		e.mu.Unlock()
		return model.FileResult{}, fileFailure(model.FileBusy, "Wait for the current file operation to finish.")
	}

	if err := m.scanAdmission(q.ServerID, e); err != nil {
		e.mu.Unlock()
		return model.FileResult{}, err
	}

	e.searching = true

	e.mu.Unlock()
	defer func() { e.mu.Lock(); e.searching = false; e.mu.Unlock() }()

	return m.readScan(ctx, d, q)
}

type folderWalk struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Caller owns e.mu through admission of the maintenance operation. A walk
// closes done after filesystem access ends and before reacquiring e.mu.
func (e *entry) drainFolderWalk(ctx context.Context) error {
	if w := e.measurement; w != nil {
		w.cancel()

		select {
		case <-w.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	return nil
}
func (m *Manager) measureFolders(ctx context.Context, d model.Deployment, e *entry, q model.FileRequest) (model.FileResult, error) {
	e.mu.Lock()
	if err := m.scanAdmission(q.ServerID, e); err != nil {
		e.mu.Unlock()
		return model.FileResult{}, err
	}

	if e.measurement != nil {
		e.mu.Unlock()
		return model.FileResult{}, fileFailure(model.FileBusy, "Wait for the current file operation to finish.")
	}

	select {
	case m.measurementSlots <- struct{}{}:
	default:
		e.mu.Unlock()
		return model.FileResult{}, fileFailure(model.FileBusy, "File scan capacity reached. Try again shortly.")
	}

	ctx, cancel := context.WithCancel(ctx)
	w := &folderWalk{cancel: cancel, done: make(chan struct{})}
	e.measurement = w
	e.mu.Unlock()

	defer func() {
		cancel()
		close(w.done)
		<-m.measurementSlots
		e.mu.Lock()
		e.measurement = nil
		e.mu.Unlock()
	}()

	return m.readScan(ctx, d, q)
}

func (m *Manager) readScan(ctx context.Context, d model.Deployment, q model.FileRequest) (model.FileResult, error) {
	volume, err := m.volume(q.ServerID)
	if err != nil {
		return model.FileResult{}, fileFailure(model.FileIO, "Game data unavailable.")
	}

	return m.fileOperations.Files(ctx, d, volume, nil, q)
}

// Caller holds the runtime entry lock.
func (m *Manager) scanAdmission(id string, e *entry) error {
	if e.Status.FileSystemBusy {
		return fileFailure(model.FileBusy, "Wait for the current file operation to finish.")
	}

	if transfer, err := m.localTransfer(id); err != nil || transfer != nil && !transfer.allowsOperations() {
		return fileFailure(model.FileBusy, "Server files are locked for a Spark transfer.")
	}

	return nil
}

// Other runtime domains (backups, configuration and server transfers) use the
// same filesystem primitives. These aliases contain no duplicate implementation.
var (
	fileFailure   = fileops.Failure
	filePath      = fileops.ValidPath
	containedPath = fileops.ContainedPath
	importedMode  = fileops.ImportedMode
)
