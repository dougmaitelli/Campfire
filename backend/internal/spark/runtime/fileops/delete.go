package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"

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

	parent := os.NewFile(uintptr(fd), path.Dir(q.Path))
	defer func() { _ = parent.Close() }()

	return deleteFailure(unlinkEntry(ctx, parent, path.Base(q.Path), q.ExpectedKind, 0, deleteRequested))
}

type deletionMode uint8

const (
	deleteRequested deletionMode = iota // a file-browser request cannot change permissions
	removeRetired                       // unlink the entire retired entry
	clearRetired                        // preserve the volume root and its quota
)

// RemoveRetiredTree removes a fenced, no-longer-live tree inside a trusted
// parent. Unlike a file-browser request, retirement can restore owner access
// to a directory solely to unlink its contents. It never enters a nested mount.
func RemoveRetiredTree(ctx context.Context, directory string) error {
	return retireTree(ctx, directory, removeRetired)
}

// ClearRetiredDirectory removes the contents of a fenced volume in place,
// retaining its inode and quota and restoring owner rwx for reuse. The volume
// must not be a link or a mount.
func ClearRetiredDirectory(ctx context.Context, directory string) error {
	return retireTree(ctx, directory, clearRetired)
}

func retireTree(ctx context.Context, directory string, mode deletionMode) error {
	parent, err := os.Open(filepath.Dir(directory))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	defer func() { _ = parent.Close() }()

	return unlinkEntry(ctx, parent, filepath.Base(directory), "", 0, mode)
}

func unlinkEntry(ctx context.Context, parent *os.File, name string, kind model.FileKind, depth int, mode deletionMode) (result error) {
	if mode != deleteRequested {
		// An upload may expire between readdir and unlink. A missing name
		// completes just this entry, not its parent or remaining siblings.
		// Verify the name itself disappeared: a missing /proc file, for
		// example, must not turn a failed mount check into success.
		defer func() {
			if errors.Is(result, unix.ENOENT) && unix.Fstatat(int(parent.Fd()), name, &unix.Stat_t{}, unix.AT_SYMLINK_NOFOLLOW) == unix.ENOENT {
				result = nil
			}
		}()
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	// Unlink never follows a link, crosses a mountpoint, or removes a directory.
	if kind != "" && kind != model.FileKindDirectory && kind != model.FileKindFile {
		return Failure(model.FileInvalid, "Invalid entry type for deletion.")
	}

	if mode != clearRetired && kind != model.FileKindDirectory {
		err := unix.Unlinkat(int(parent.Fd()), name, 0)
		if kind == model.FileKindFile || !errors.Is(err, unix.EISDIR) {
			return err
		}
	}

	if mode == deleteRequested && depth > model.MaxFolderDepth {
		return Failure(model.FileLimitExceeded, "Directory exceeds the deletion depth limit. Some items may already have been removed.")
	}

	var (
		dir *os.File
		err error
	)
	if mode == removeRetired {
		// An empty directory can be unlinked without opening it or changing
		// its permissions. A mountpoint returns EBUSY here.
		if err := unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR); !errors.Is(err, unix.ENOTEMPTY) && !errors.Is(err, unix.EEXIST) {
			return err
		}
	}

	childMode := deleteRequested
	if mode == deleteRequested {
		dir, err = openPinnedNode(parent, name, unix.O_DIRECTORY|unix.O_RDONLY)
	} else {
		dir, err = openRetiredDir(parent, name, mode)
		childMode = removeRetired
	}

	if err != nil {
		return err
	}

	defer func() { _ = dir.Close() }()

	const batch = 64
	for {
		names, err := dir.Readdirnames(batch)
		for _, child := range names {
			if err := unlinkEntry(ctx, dir, child, "", depth+1, childMode); err != nil {
				return err
			}
		}

		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}

		if len(names) == 0 || (len(names) < batch && mode != clearRetired) {
			break
		}

		// Unlink can reorder the directory. Start a new stream on the same
		// pinned inode; for a retained root, require a fresh empty listing.
		next, err := openSearchDir(dir, ".")
		if err != nil {
			return err
		}

		_ = dir.Close()
		dir = next
	}

	var original, current unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &original); err != nil {
		return err
	}

	if err := unix.Fstatat(int(parent.Fd()), name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}

	if original.Dev != current.Dev || original.Ino != current.Ino {
		return Failure(model.FileConflict, "Directory changed during deletion. Refresh and try again.")
	}

	if mode == clearRetired {
		return nil
	}

	return unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR)
}

// name is a single readdir entry (or the trusted tree's basename). O_PATH
// pins even a mode-000 directory before checking its mount and changing it.
func openRetiredDir(parent *os.File, name string, mode deletionMode) (*os.File, error) {
	pin, err := openPinnedNode(parent, name, unix.O_PATH|unix.O_DIRECTORY)

	fallback := errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM)
	if fallback {
		fd, err := unix.Openat(int(parent.Fd()), name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}

		pin = os.NewFile(uintptr(fd), name)
	} else if err != nil {
		return nil, err
	}
	defer func() { _ = pin.Close() }()

	if fallback {
		parentMount, err := fileMountID(parent)
		if err != nil {
			return nil, err
		}

		childMount, err := fileMountID(pin)
		if err != nil {
			return nil, err
		}

		if childMount != parentMount {
			return nil, unix.EXDEV
		}
	}

	var info unix.Stat_t
	if err := unix.Fstat(int(pin.Fd()), &info); err != nil {
		return nil, err
	}

	// A retained volume must be writable by its owner (often the game UID,
	// not Spark). For discarded directories only restore Spark's own access.
	if info.Mode&0700 != 0700 && (mode == clearRetired || info.Uid == uint32(os.Geteuid())) {
		if err := unix.Chmod("/proc/self/fd/"+strconv.Itoa(int(pin.Fd())), (info.Mode&07777)|0700); err != nil {
			return nil, err
		}
	}

	return openSearchDir(pin, ".")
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
