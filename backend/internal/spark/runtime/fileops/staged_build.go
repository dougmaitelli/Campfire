package fileops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/workprogress"

	"golang.org/x/sys/unix"
)

// Both synchronous requests and long-running sessions enter here. Builders
// produce just the private payload; they cannot forget cleanup or publish early.
func (m *Manager) runStagedBuild(ctx context.Context, d model.Deployment, root *os.Root, volume string, q model.FileRequest) (model.FileResult, error) {
	result := model.FileResult{ServerID: q.ServerID, Path: q.Destination}
	if q.Execution() != model.FileStagedBuild {
		return result, Failure(model.FileInvalid, "Unsupported staged operation.")
	}

	if q.Operation == model.FileOperationCopy {
		var cancel context.CancelFunc

		ctx, cancel = context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
	}

	err := publishNew(ctx, root, q.Destination, func(base *os.File, stage *privateStage) error {
		switch q.Operation {
		case model.FileOperationCopy:
			err := m.buildCopy(ctx, d, volume, q, base, stage)

			var problem *model.FileError
			if err != nil && !errors.As(err, &problem) {
				return Failure(model.FileIO, "Copy did not finish. No copy was published.")
			}

			return err
		case model.FileOperationCompress:
			return m.buildArchive(ctx, d, root, volume, q, stage)
		default:
			return Failure(model.FileInvalid, "Unsupported staged operation.")
		}
	})
	if err == nil && q.Operation == model.FileOperationCompress {
		m.ArchiveChanged(d.ServerID, q.Destination)
	}

	return result, err
}

func (m *Manager) buildArchive(ctx context.Context, d model.Deployment, root *os.Root, volume string, q model.FileRequest, stage *privateStage) error {
	sources, err := archiveSources(root, q)
	if err != nil {
		return err
	}

	fd, err := unix.Openat(int(stage.dir.Fd()), stage.name, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC, 0600)
	if err != nil {
		return ArchiveFailure(err)
	}

	f := os.NewFile(uintptr(fd), stage.name)

	err = m.compressFiles(ctx, d, root, sources, f, q.Destination)
	if err = errors.Join(err, f.Close()); err != nil {
		return ArchiveFailure(err)
	}

	workprogress.New(ctx, workprogress.Committing, 0).Flush()

	return CheckWriteCapacity(ctx, volume, m.LogicalDiskLimitMB(d.Configuration.DiskMB), 0, 0)
}

// Publish an empty destination but retain its directory handle for operations
// that intentionally expose partial progress. Never reopen the public name.
func publishEmptyDirectory(ctx context.Context, root *os.Root, name string) (*os.Root, error) {
	var target *os.Root

	err := publishNew(ctx, root, name, func(_ *os.File, stage *privateStage) error {
		if err := unix.Mkdirat(int(stage.dir.Fd()), stage.name, 0700); err != nil {
			return err
		}

		// Pin the payload itself before opening a Root. The game can move or
		// replace the wrapper in the volume even before publication.
		dir, err := openPublicationDir(stage.dir, stage.name)
		if err != nil {
			return err
		}

		defer func() { _ = dir.Close() }()

		target, err = os.OpenRoot(fmt.Sprintf(publicationFDPath, dir.Fd()))

		return err
	})
	if err != nil {
		if target != nil {
			_ = target.Close()
		}

		return nil, err
	}

	return target, nil
}

// Pin both publication parents, build privately on the same volume, and never
// replace an entry that appears while the build is running.
func publishNew(ctx context.Context, root *os.Root, destination string, build func(*os.File, *privateStage) error) error {
	if !ValidPath(destination, false) {
		return Failure(model.FileInvalid, "Invalid destination.")
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	base, err := root.Open(".")
	if err != nil {
		return Failure(model.FileIO, "Could not open game data.")
	}

	defer func() { _ = base.Close() }()

	parent, err := openPublicationDir(base, path.Dir(destination))
	if err != nil {
		return Failure(model.FileInvalid, "Choose an existing destination directory inside game data.")
	}

	defer func() { _ = parent.Close() }()

	name := path.Base(destination)
	conflict := func() error {
		return Failure(model.FileConflict, fmt.Sprintf("Destination %q already exists. Choose a new name; existing entries are not merged or overwritten.", destination))
	}

	var existing unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), name, &existing, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return conflict()
		}

		return Failure(model.FileIO, "Could not inspect destination.")
	}

	stage, err := createPrivateStage(base)
	if err != nil {
		return Failure(model.FileIO, "Could not prepare a private staging directory.")
	}
	defer stage.close(base)

	if err := build(base, stage); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := renameNoReplaceAt(int(stage.dir.Fd()), stage.name, int(parent.Fd()), name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return conflict()
		}

		return Failure(model.FileIO, "Could not publish file operation result.")
	}

	return nil
}
