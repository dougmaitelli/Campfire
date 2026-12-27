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
	"strings"
	"syscall"
	"time"

	"campfire/internal/shared/backuparchive"
	"campfire/internal/shared/gamepath"
	"campfire/internal/shared/model"
	"campfire/internal/shared/workprogress"
	filearchive "campfire/internal/spark/runtime/fileops/archive"
)

const backupBytes = backuparchive.ExpandedLimit
const backupEntries = backuparchive.EntryLimit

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
