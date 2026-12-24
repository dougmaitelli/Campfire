package runtime

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/gamepath"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
	"campfire/internal/shared/workprogress"
	filearchive "campfire/internal/spark/runtime/fileops/archive"
)

const backupBytes = backuparchive.ExpandedLimit
const backupEntries = backuparchive.EntryLimit
const restoreCommitMarker = "restore-committed"

// If publication was interrupted between renames, preserve both directories
// until an operator recovers or explicitly deletes the server.
func (m *Manager) cleanInterruptedRestoreStages(ctx context.Context, id string) error {
	root := m.root(id)
	if _, err := os.Lstat(filepath.Join(root, "restore-previous")); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".restore-") {
			if err := m.removeGameData(ctx, filepath.Join(root, entry.Name())); err != nil {
				return err
			}
		}
	}

	return nil
}

// The marker outlives filesystem replacement until installed state is durable.
// Recovery is safe whether the previous directory was removed or still exists.
func (m *Manager) recoverCommittedRestore(id string, e *entry) error {
	marker := filepath.Join(m.root(id), restoreCommitMarker)

	info, err := os.Lstat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil || !info.Mode().IsRegular() {
		return errors.New("could not read restoration commit marker")
	}

	// Empty markers from older versions carry no proof of a full restore.
	if info.Size() > 32 {
		return errors.New("invalid restoration commit marker")
	}

	mode, err := os.ReadFile(marker)
	if err != nil {
		return err
	}

	switch model.BackupMode(mode) {
	case model.BackupModeFull:
		e.UpdateIncomplete = false
	case "", model.BackupModeSavedata:
	default:
		return errors.New("invalid restoration commit mode")
	}

	// The durable marker commits the replacement, even if a subsequent
	// state write or cleanup fails. No game upload belongs to the new volume.
	e.closeGameUploads()

	e.Installed = true
	if err := m.persist(id, e); err != nil {
		return err
	}

	if err := syncBackupDirectory(m.root(id)); err != nil {
		return err
	}

	if err := m.removeGameData(m.ctx, filepath.Join(m.root(id), "restore-previous")); err != nil {
		return fmt.Errorf("game data restored; previous data cleanup requires operator attention: %w", err)
	}

	if err := os.Remove(marker); err != nil {
		return err
	}

	return syncBackupDirectory(m.root(id))
}

func backupName(name string) bool {
	return model.BackupName(name)
}

func (m *Manager) backupStopped(ctx context.Context, id string) error {
	state, err := m.inspect(ctx, id)
	if err != nil {
		return errors.New("could not verify server state")
	}

	if !stoppedOrMissing(state) {
		return errors.New("stop the server before this operation")
	}

	return nil
}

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

type backupReader struct {
	ctx context.Context
	io.Reader
}

func (r backupReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}

	return r.Reader.Read(p)
}

func (m *Manager) backup(ctx context.Context, d model.Deployment, id string, e *entry, options model.BackupOptions) (err error) {
	if err := options.Validate(); err != nil {
		return err
	}

	if options.StopServer {
		state, inspectErr := m.inspect(ctx, d.ServerID)
		if inspectErr != nil {
			return inspectErr
		}

		if state == string(model.RuntimeStateRunning) {
			defer func() {
				if m.ctx.Err() != nil {
					err = errors.Join(err, errors.New("spark runtime stopped before the server could restart after backup"))
					return
				}

				restartCtx, cancel := context.WithTimeout(m.ctx, time.Minute)
				defer cancel()

				m.backupPhase(e, model.RuntimeStateStarting, "Starting server after backup")

				if startErr := m.start(restartCtx, d, e); startErr != nil {
					err = errors.Join(err, fmt.Errorf("restart after backup: %w", startErr))
				}
			}()

			m.backupPhase(e, model.RuntimeStateStopping, "Stopping server for backup")

			if err := m.stop(ctx, d); err != nil {
				return fmt.Errorf("stop for backup: %w", err)
			}
		}

		if err := m.backupStopped(ctx, d.ServerID); err != nil {
			return err
		}

		m.backupPhase(e, model.RuntimeStateStopped, "Creating backup")
	}

	return m.createBackup(ctx, d, id, e, options)
}

func (m *Manager) backupPhase(e *entry, state model.RuntimeState, progress string) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.Status.State, e.Status.Ready = state, false
	e.Status.Progress, e.Status.OperationState = progress, model.OperationRunning
	e.Status.WorkProgress = nil
}

// walkPublishedData excludes private file-operation staging from durable
// snapshots, including a staged directory and everything under it.
func walkPublishedData(root fs.FS, visit fs.WalkDirFunc) error {
	return fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && gamepath.IsStagingName(entry.Name()) {
			if entry.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		return visit(name, entry, err)
	})
}

func (m *Manager) createBackup(ctx context.Context, d model.Deployment, id string, e *entry, options model.BackupOptions) error {
	m.progress(d.ServerID, e, "Creating backup")
	ctx = runtimeProgress(ctx, e)
	workprogress.New(ctx, workprogress.Preparing, 0)

	directory := filepath.Join(m.root(d.ServerID), "backups")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return errors.New("could not prepare backup storage")
	}

	if err := admitBackup(directory, "", ""); err != nil {
		return err
	}

	file, err := os.CreateTemp(directory, backupCreationPrefix)
	if err != nil {
		return errors.New("could not prepare backup")
	}
	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()

	volume, err := m.volume(d.ServerID)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(volume)
	if err != nil {
		return errors.New("game data unavailable")
	}
	defer func() { _ = root.Close() }()

	archive := filearchive.NewTarGzipWriter(ctx, file)

	if err := writeBackupManifest(archive, root, options); err != nil {
		_ = archive.Close()

		return err
	}

	var total int64

	count := 0
	err = walkPublishedData(root.FS(), func(name string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if name == "." {
			return nil
		}

		if !options.Includes(name) {
			ancestor := false
			for _, selected := range options.Paths {
				ancestor = ancestor || strings.HasPrefix(selected.Path, name+"/")
			}

			if item.IsDir() && !ancestor {
				return fs.SkipDir
			}

			return nil
		}

		if name == model.BackupMetadataName || strings.HasPrefix(name, model.BackupMetadataName+"/") {
			return errors.New("game data contains the reserved backup metadata filename")
		}

		count++
		if count > backupEntries || !filePath(name, false) {
			return errors.New("backup contains too many entries or invalid paths")
		}

		if err := containedPath(root, name, false); err != nil {
			return err
		}

		input, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer func() { _ = input.Close() }()

		info, err := input.Stat()
		if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			return errors.New("backups cannot contain links or special files")
		}

		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}

		header.Name = name
		header.Uid, header.Gid = 0, 0
		header.Uname, header.Gname = "", ""
		header.Mode &= 0777

		total += header.Size
		if total > backupBytes {
			return errors.New("backup exceeds 100 GiB")
		}

		if err := archive.WriteHeader(header); err != nil {
			return err
		}

		if info.Mode().IsRegular() {
			_, err = io.CopyN(archive, backupReader{ctx, input}, info.Size())
		}

		return err
	})

	archiveErr := archive.Close()
	if err == nil && archiveErr == nil && ctx.Err() == nil {
		workprogress.New(ctx, workprogress.Committing, 0)
	}

	syncErr := file.Sync()

	closeErr := file.Close()
	if err != nil || archiveErr != nil || syncErr != nil || closeErr != nil {
		return errors.New("backup failed; check disk space, data paths, links and the 100 GiB/100000-entry limits")
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := admitBackup(directory, filepath.Base(file.Name()), ""); err != nil {
		return err
	}

	if err := os.Rename(file.Name(), filepath.Join(directory, options.Mode.ArchiveName(id))); err != nil {
		return errors.New("could not publish backup")
	}

	if err := syncBackupDirectory(directory); err != nil {
		return errors.New("backup created but storage synchronization failed")
	}

	return nil
}

func syncBackupDirectory(directory string) error {
	file, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	return file.Sync()
}

// RestoreMember supplies the logical bytes and size of a regular file in a
// recognized archive. Path policy, quotas and publication remain Spark's.
type RestoreMember func(string, io.Reader, int64) (io.Reader, int64, error)

func extractBackup(ctx context.Context, input io.Reader, directory string, limit, inputSize int64, decode RestoreMember) error {
	archive, err := filearchive.NewTarGzipReader(ctx, backupReader{ctx, input}, inputSize)
	if err != nil {
		return err
	}
	defer func() { _ = archive.Close() }()

	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	tree := make(backuparchive.Tree)

	type directoryMode struct {
		name string
		mode fs.FileMode
	}

	var (
		directories []directoryMode
		copier      sparseFileCopier
	)

	var total int64

	manifest := backupManifest{BackupOptions: model.BackupOptions{Mode: model.BackupModeFull}}

	for count := 0; ; count++ {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return err
		}

		if header.Name == model.BackupMetadataName && count == 0 {
			manifest, err = backuparchive.Decode(archive, header)
			if err != nil {
				return err
			}

			continue
		}

		name, err := tree.Add(manifest, header.Name, header.Typeflag)
		if err != nil {
			return err
		}

		if header.Size < 0 {
			return errors.New("invalid backup entry or archive limit exceeded")
		}

		var content io.Reader = archive

		size := header.Size
		if decode != nil && header.Typeflag == tar.TypeReg {
			content, size, err = decode(name, content, size)
			if err != nil {
				return err
			}
		}

		if size < 0 || size > limit-total {
			return errors.New("invalid backup entry or archive limit exceeded")
		}

		total += size

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}

		if header.Typeflag == tar.TypeDir {
			if err := root.MkdirAll(name, 0700); err != nil {
				return err
			}

			directories = append(directories, directoryMode{name: name, mode: importedMode(fs.ModeDir)})

			continue
		}

		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}

		copyErr := copier.copy(file, backupReader{ctx, content}, size)
		modeErr := file.Chmod(importedMode(fs.FileMode(header.Mode)))
		syncErr := file.Sync()

		closeErr := file.Close()
		if copyErr != nil || modeErr != nil || syncErr != nil || closeErr != nil {
			return errors.New("could not extract backup file")
		}
	}

	if _, err := tree.Validate(manifest); err != nil {
		return err
	}

	// Consume the gzip footer to verify its checksum; reject excessive trailing data.
	n, err := io.Copy(io.Discard, io.LimitReader(archive.Trailing(), 1<<20))
	if err != nil || n == 1<<20 {
		return errors.New("backup checksum or trailing data is invalid")
	}

	// Normalize directory permissions after their children have been extracted.
	sort.Slice(directories, func(i, j int) bool { return len(directories[i].name) > len(directories[j].name) })

	for _, item := range directories {
		if err := root.Chmod(item.name, item.mode); err != nil {
			return err
		}
	}

	return nil
}

func (m *Manager) restoreBackup(ctx context.Context, d model.Deployment, name string, e *entry) (result error) {
	defer m.folderSizes.Invalidate(d.ServerID, ".")

	m.progress(d.ServerID, e, "Validating and preparing backup")
	ctx = runtimeProgress(ctx, e)
	workprogress.New(ctx, workprogress.Preparing, 0)

	if !backupName(name) {
		return errors.New("invalid backup name")
	}

	if err := m.backupStopped(ctx, d.ServerID); err != nil {
		return err
	}

	root, err := os.OpenRoot(filepath.Join(m.root(d.ServerID), "backups"))
	if err != nil {
		return errors.New("backup storage unavailable")
	}
	defer func() { _ = root.Close() }()

	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errors.New("backup not found")
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("invalid backup file")
	}

	manifest, err := readBackupManifest(file)
	if err != nil {
		return errors.New("backup validation failed; original game data was preserved")
	}

	e.mu.Lock()
	installed, partial := e.Installed, e.UpdateIncomplete
	e.mu.Unlock()

	if partial && manifest.Mode != model.BackupModeFull {
		return errors.New("game update incomplete; retry update before restoring save data, or restore a full backup")
	}

	if !installed && manifest.Format != backuparchive.Format {
		return errors.New("an uninstalled server requires a portable backup")
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}

	stage, err := os.MkdirTemp(m.root(d.ServerID), ".restore-")
	if err != nil {
		return errors.New("could not prepare restoration")
	}
	defer func() { result = errors.Join(result, m.removeGameData(context.WithoutCancel(ctx), stage)) }()
	// A separate project gives the staged replacement its own full allocation;
	// the project follows the directory when it is renamed into place.
	if err := m.prepareQuota(ctx, stage, d.Configuration.DiskMB); err != nil {
		return err
	}

	limit := backupBytes
	if logicalMB := m.logicalDiskLimitMB(d.Configuration.DiskMB); logicalMB > 0 {
		limit = min(limit, logicalMB<<20)
	}

	var decode RestoreMember
	if m.restoreDecoder != nil {
		decode, err = m.restoreDecoder(backupReader{ctx, io.NewSectionReader(file, 0, info.Size())}, info.Size())
		if err != nil {
			return errors.New("could not prepare backup contents; original game data was preserved")
		}
	}

	if err := extractBackup(ctx, file, stage, limit, info.Size(), decode); err != nil {
		return errors.New("backup validation failed; original game data was preserved")
	}

	workprogress.New(ctx, workprogress.Validating, 0)

	if !installed && manifest.Format == backuparchive.Format && manifest.Mode == model.BackupModeFull {
		m.progress(d.ServerID, e, "Preparing runtime image")

		if err := m.prepareRuntimeImage(ctx, d, e, true); err != nil {
			return err
		}
	}

	if !installed && manifest.Mode == model.BackupModeSavedata {
		m.progress(d.ServerID, e, "Installing game files before restoring save data")

		if err := m.install(ctx, d, e); err != nil {
			return err
		}
	}

	workprogress.New(ctx, workprogress.Restoring, 0)

	if manifest.Mode == model.BackupModeSavedata {
		volume, err := m.volume(d.ServerID)
		if err != nil {
			return err
		}

		if err := preserveInstallation(ctx, volume, stage, manifest.BackupOptions, limit); err != nil {
			return errors.New("could not preserve installed files; original game data was preserved")
		}
	}

	if err := m.Ownership(stage, d.Ember.User); err != nil {
		return errors.New("could not assign restored game ownership; original game data was preserved")
	}

	if err := m.prepareQuota(ctx, stage, d.Configuration.DiskMB); err != nil {
		return err
	}

	if err := filepath.WalkDir(stage, func(name string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if item.IsDir() {
			return syncBackupDirectory(name)
		}

		return nil
	}); err != nil {
		return errors.New("could not synchronize staged restoration; original game data was preserved")
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := m.backupStopped(ctx, d.ServerID); err != nil {
		return err
	}

	previous := filepath.Join(m.root(d.ServerID), "restore-previous")
	if _, err := os.Lstat(previous); !errors.Is(err, os.ErrNotExist) {
		return errors.New("previous restore data requires operator recovery before another restore")
	}

	state, err := m.inspect(ctx, d.ServerID)
	if err != nil {
		return errors.New("could not inspect stopped container")
	}

	if state != "missing" {
		if err := m.containers().RemoveContainer(ctx, container(d.ServerID), false); err != nil {
			return errors.New("could not remove stopped container; original game data was preserved")
		}
	}

	m.progress(d.ServerID, e, "Replacing game data")
	workprogress.New(ctx, workprogress.Committing, 0)

	volume, err := m.volume(d.ServerID)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(volume, 0700); err != nil {
		return err
	}

	if err := os.Rename(volume, previous); err != nil {
		return errors.New("could not preserve original game data")
	}

	if err := syncBackupDirectory(m.root(d.ServerID)); err != nil {
		_ = os.Rename(previous, volume)
		return errors.New("could not synchronize preserved game data; inspect restore-previous before retrying")
	}

	if err := os.Rename(stage, volume); err != nil {
		if rollbackErr := os.Rename(previous, volume); rollbackErr != nil {
			return errors.New("restore failed; original data is preserved in restore-previous and requires operator recovery")
		}

		return errors.New("restore failed; original game data was preserved")
	}

	if err := syncBackupDirectory(m.root(d.ServerID)); err != nil {
		return errors.New("restored data synchronization failed; original data remains in restore-previous for operator recovery")
	}

	if err := writeAtomic(filepath.Join(m.root(d.ServerID), restoreCommitMarker), []byte(manifest.Mode), 0600); err != nil {
		return errors.New("could not record restoration commit; original data remains in restore-previous")
	}

	if err := syncBackupDirectory(m.root(d.ServerID)); err != nil {
		return errors.New("could not synchronize restoration commit; original data remains in restore-previous")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	return m.recoverCommittedRestore(d.ServerID, e)
}
