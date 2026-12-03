package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

// Build privately and publish the whole copy in one no-replace rename.
func (m *Manager) copyEntry(ctx context.Context, d model.Deployment, root *os.Root, volume string, q model.FileRequest) (model.FileResult, error) {
	result := model.FileResult{ServerID: q.ServerID, Path: q.Destination}
	if !ValidPath(q.Destination, false) || q.Path == q.Destination || strings.HasPrefix(q.Destination, q.Path+"/") {
		return result, Failure(model.FileInvalid, "Choose a new destination outside the source folder.")
	}

	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	base, err := root.Open(".")
	if err != nil {
		return result, err
	}

	defer func() { _ = base.Close() }()

	parent, err := openCopyNode(base, path.Dir(q.Destination), unix.O_DIRECTORY|unix.O_RDONLY)
	if err != nil {
		return result, Failure(model.FileInvalid, "Choose an existing destination directory inside game data.")
	}

	defer func() { _ = parent.Close() }()

	var existing unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), path.Base(q.Destination), &existing, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return result, Failure(model.FileConflict, "Destination already exists.")
		}

		return result, Failure(model.FileIO, "Could not inspect copy destination.")
	}

	budget := model.FileTransferLimit

	if mb := m.LogicalDiskLimitMB(d.Configuration.DiskMB); mb > 0 {
		used, err := FileUsage(ctx, volume)
		if err != nil {
			return result, err
		}

		budget = min(budget, mb*1024*1024-used)
	}

	walk := copyWalk{remaining: 10000, bytes: budget, owner: func(f *os.File) error { return m.FileOwner(f, d.Ember.User) }}

	stage, err := createCopyStage(base)
	if err != nil {
		return result, Failure(model.FileIO, "Could not prepare a private copy.")
	}
	defer stage.close(base)

	err = walk.copy(ctx, base, q.Path, stage.dir, stage.name, q.Destination)
	if err == nil {
		err = ctx.Err()
	}

	if err == nil {
		err = unix.Renameat2(int(stage.dir.Fd()), stage.name, int(parent.Fd()), path.Base(q.Destination), unix.RENAME_NOREPLACE)
	}

	if err != nil {
		var problem *model.FileError
		if errors.As(err, &problem) {
			return result, err
		}

		if errors.Is(err, os.ErrExist) {
			return result, Failure(model.FileConflict, "Destination already exists.")
		}

		return result, Failure(model.FileIO, "Copy did not finish. No copy was published.")
	}

	return result, nil
}

type copyWalk struct {
	remaining int
	bytes     int64
	owner     func(*os.File) error
}

func openCopyNode(parent *os.File, name string, flags uint64) (*os.File, error) {
	fd, err := openWithinMount(int(parent.Fd()), name, flags)
	if err != nil {
		return nil, err
	}

	return os.NewFile(uintptr(fd), name), nil
}

func (w *copyWalk) copy(ctx context.Context, srcDir *os.File, src string, dstDir *os.File, dst, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	w.remaining--
	if w.remaining < 0 || !ValidPath(destination, false) {
		return Failure(model.FileLimitExceeded, "Copy exceeds the entry or destination path limit.")
	}

	node, err := openCopyNode(srcDir, src, unix.O_PATH)
	if err != nil {
		return err
	}

	defer func() { _ = node.Close() }()

	info, err := node.Stat()
	if err != nil {
		return err
	}

	folder := path.Dir(destination)
	if info.IsDir() {
		folder = destination
	}

	if model.FolderDepth(folder) > model.MaxFolderDepth {
		return Failure(model.FileLimitExceeded, "Copy destination exceeds the browser depth limit.")
	}

	if !info.IsDir() && !info.Mode().IsRegular() {
		return Failure(model.FileInvalid, "Copy supports only regular files and folders.")
	}

	input, err := os.Open("/proc/self/fd/" + strconv.Itoa(int(node.Fd())))
	if err != nil {
		return err
	}

	defer func() { _ = input.Close() }()

	var output *os.File

	if info.IsDir() {
		if err := unix.Mkdirat(int(dstDir.Fd()), dst, 0700); err != nil {
			return err
		}

		output, err = openCopyNode(dstDir, dst, unix.O_RDONLY|unix.O_DIRECTORY)
	} else {
		if info.Size() > w.bytes {
			return Failure(model.FileLimitExceeded, "Copy exceeds the available disk allocation or transfer limit.")
		}

		w.bytes -= info.Size()

		fd, createErr := unix.Openat(int(dstDir.Fd()), dst, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
		if createErr != nil {
			return createErr
		}

		output = os.NewFile(uintptr(fd), dst)
	}

	if err != nil {
		return err
	}

	defer func() { _ = output.Close() }()

	if info.IsDir() {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}

			names, readErr := input.Readdirnames(64)
			for _, name := range names {
				if ReservedPath(name) {
					continue
				}

				if !ValidPath(name, false) {
					return os.ErrInvalid
				}

				if err := w.copy(ctx, input, name, output, name, path.Join(destination, name)); err != nil {
					return err
				}
			}

			if errors.Is(readErr, io.EOF) {
				break
			}

			if readErr != nil {
				return readErr
			}
		}
	} else {
		if _, err := io.CopyN(output, contextReader{ctx, input}, info.Size()); err != nil {
			return err
		}

		if err := output.Sync(); err != nil {
			return err
		}
	}

	if err := w.owner(output); err != nil {
		return err
	}

	return output.Chmod(info.Mode().Perm())
}
