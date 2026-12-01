package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

// Start at the data-volume descriptor, not the target's parent: a mount may
// occur in an intermediate component as well as inside the selected tree.
func deleteConfirmed(ctx context.Context, root *os.Root, q model.FileRequest) error {
	if !ValidPath(q.Path, false) {
		return Failure(model.FileInvalid, "Invalid file path.")
	}

	base, err := root.Open(".")
	if err != nil {
		return deleteFailure(err)
	}

	defer func() { _ = base.Close() }()

	fd, err := openWithinMount(int(base.Fd()), path.Dir(q.Path), unix.O_DIRECTORY|unix.O_RDONLY)
	if err != nil {
		return deleteFailure(err)
	}

	defer func() { _ = unix.Close(fd) }()

	return deleteFailure(unlinkEntry(ctx, fd, path.Base(q.Path), q.ExpectedKind, 0))
}

func unlinkEntry(ctx context.Context, parent int, name string, kind model.FileKind, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Unlink never follows a link, crosses a mountpoint, or removes a directory.
	if kind != "" && kind != model.FileKindDirectory && kind != model.FileKindFile {
		return Failure(model.FileInvalid, "Invalid entry type for deletion.")
	}

	if kind != model.FileKindDirectory {
		err := unix.Unlinkat(parent, name, 0)
		if kind == model.FileKindFile || !errors.Is(err, unix.EISDIR) {
			return err
		}
	}

	if depth > model.MaxFolderDepth {
		return Failure(model.FileLimitExceeded, "Directory exceeds the deletion depth limit. Some items may already have been removed.")
	}

	fd, err := openWithinMount(parent, name, unix.O_DIRECTORY|unix.O_RDONLY)
	if err != nil {
		return err
	}

	dir := os.NewFile(uintptr(fd), name)
	defer func() { _ = dir.Close() }()

	for {
		names, err := dir.Readdirnames(64)
		for _, child := range names {
			if err := unlinkEntry(ctx, fd, child, "", depth+1); err != nil {
				return err
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return err
		}
	}

	var original, current unix.Stat_t
	if err := unix.Fstat(fd, &original); err != nil {
		return err
	}

	if err := unix.Fstatat(parent, name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}

	if original.Dev != current.Dev || original.Ino != current.Ino {
		return Failure(model.FileConflict, "Directory changed during deletion. Refresh and try again.")
	}

	return unix.Unlinkat(parent, name, unix.AT_REMOVEDIR)
}
func deleteFailure(err error) error {
	var ferr *model.FileError
	switch {
	case err == nil, errors.As(err, &ferr), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, unix.EXDEV), errors.Is(err, unix.EBUSY):
		return Failure(model.FileConflict, "Deletion stopped at a mount boundary. Some items may already have been removed.")
	case errors.Is(err, os.ErrNotExist):
		return Failure(model.FileNotFound, "File or directory not found.")
	case errors.Is(err, unix.EISDIR), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ELOOP):
		return Failure(model.FileConflict, "Entry type changed. Refresh and try again.")
	default:
		return Failure(model.FileConflict, "Could not delete entry or all of its contents. Refresh and try again.")
	}
}
