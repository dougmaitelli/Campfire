package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

func (m *Manager) buildCopy(ctx context.Context, d model.Deployment, volume string, q model.FileRequest, base *os.File, stage *privateStage) error {
	if q.Path == q.Destination || strings.HasPrefix(q.Destination, q.Path+"/") {
		return Failure(model.FileInvalid, "Choose a new destination outside the source folder.")
	}

	budget := model.FileTransferLimit

	if mb := m.LogicalDiskLimitMB(d.Configuration.DiskMB); mb > 0 {
		used, err := FileUsage(ctx, volume)
		if err != nil {
			return err
		}

		budget = min(budget, mb*1024*1024-used)
	}

	walk := copyWalk{remaining: 10000, bytes: budget, owner: func(f *os.File) error { return m.FileOwner(f, d.Ember.User) }}

	return walk.copy(ctx, base, q.Path, stage.dir, stage.name, q.Destination)
}

type copyWalk struct {
	remaining int
	bytes     int64
	owner     func(*os.File) error
}

func (w *copyWalk) copy(ctx context.Context, srcDir *os.File, src string, dstDir *os.File, dst, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	w.remaining--
	if w.remaining < 0 || !ValidPath(destination, false) {
		return Failure(model.FileLimitExceeded, "Copy exceeds the entry or destination path limit.")
	}

	node, err := openPinnedNode(srcDir, src, unix.O_PATH)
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

		output, err = openPinnedNode(dstDir, dst, unix.O_RDONLY|unix.O_DIRECTORY)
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
