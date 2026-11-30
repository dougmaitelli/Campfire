package fileops

import (
	"campfire/internal/shared/model"
	"context"
	"errors"
	"io"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// File confirmations never authorize recursive removal. The kernel enforces
// the kind at unlink time, even if the pathname changed after it was listed.
func deleteConfirmed(ctx context.Context, root *os.Root, q model.FileRequest) error {
	parent, name, err := openDataParent(root, q.Path)
	if err != nil {
		return deleteFailure(err)
	}
	defer func() { _ = parent.Close() }()

	fd := int(parent.Fd())
	if q.ExpectedKind == model.FileKindFile {
		return deleteFailure(unix.Unlinkat(fd, name, 0))
	}

	if q.ExpectedKind != model.FileKindDirectory {
		return Failure(model.FileInvalid, "Invalid entry type for deletion.")
	}

	dir, err := openSearchDir(parent, name)
	if err != nil {
		return deleteFailure(err)
	}

	defer func() { _ = dir.Close() }()

	pinned, err := os.OpenRoot("/proc/self/fd/" + strconv.Itoa(int(dir.Fd())))
	if err != nil {
		return deleteFailure(err)
	}

	defer func() { _ = pinned.Close() }()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		children, err := dir.Readdirnames(64)
		for _, child := range children {
			if err := pinned.RemoveAll(child); err != nil {
				return deleteFailure(err)
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return deleteFailure(err)
		}
	}

	var original, current unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &original); err != nil {
		return deleteFailure(err)
	}

	if err := unix.Fstatat(fd, name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return deleteFailure(err)
	}

	if original.Dev != current.Dev || original.Ino != current.Ino {
		return Failure(model.FileConflict, "Directory changed during deletion. Refresh and try again.")
	}

	return deleteFailure(unix.Unlinkat(fd, name, unix.AT_REMOVEDIR))
}
func deleteFailure(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, os.ErrNotExist):
		return Failure(model.FileNotFound, "File or directory not found.")
	case errors.Is(err, unix.EISDIR), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ELOOP):
		return Failure(model.FileConflict, "Entry type changed. Refresh and try again.")
	default:
		return Failure(model.FileConflict, "Could not delete entry or all of its contents. Refresh and try again.")
	}
}
