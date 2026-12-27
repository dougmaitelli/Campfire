package runtime

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"

	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/model"
	"campfire/internal/shared/workprogress"
	filearchive "campfire/internal/spark/runtime/fileops/archive"
)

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

	return m.publishRestore(ctx, d.ServerID, e, stage, manifest.Mode)
}
