package fileops

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

const chmodTreeLimit = 10000

// SupportsRecursivePermissions checks that this process can use the same mount
// boundary and pinned-descriptor path required by the real traversal.
func SupportsRecursivePermissions(directory string) bool {
	base, err := unix.Open(directory, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(base) }()

	fd, err := openWithinMount(base, ".", unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(fd) }()

	_, err = os.Stat("/proc/self/fd/" + strconv.Itoa(fd))

	return err == nil
}

// Change descendants before their directory: the requested mode may remove
// traversal permission. Keep directory descriptors pinned across the walk.
func chmodTree(ctx context.Context, root *os.Root, q model.FileRequest) error {
	if model.FolderDepth(q.Path) > model.MaxFolderDepth {
		return Failure(model.FileLimitExceeded, "Folder is beyond the browser depth limit.")
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	dir, err := root.Open(".")
	if err != nil {
		return Failure(model.FileIO, "Could not open the game directory.")
	}

	for _, part := range strings.Split(q.Path, "/") {
		fd, err := openWithinMount(int(dir.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY)
		_ = dir.Close()

		if errors.Is(err, unix.ENOSYS) {
			return Failure(model.FileUnsupportedCapability, "Recursive permissions require openat2 support on this Spark.")
		}

		if err != nil {
			return Failure(model.FileInvalid, "Select a directory for recursive permissions.")
		}

		dir = os.NewFile(uintptr(fd), part)
	}

	defer func() { _ = dir.Close() }()

	remaining := chmodTreeLimit

	return chmodDirectory(ctx, dir, q.Path, fs.FileMode(q.Mode), &remaining)
}

func chmodDirectory(ctx context.Context, dir *os.File, rel string, mode fs.FileMode, remaining *int) error {
	for {
		if ctx.Err() != nil {
			return chmodTreeLimitError()
		}

		names, err := dir.Readdirnames(64)
		for _, name := range names {
			if ctx.Err() != nil || *remaining <= 0 {
				return chmodTreeLimitError()
			}

			*remaining--

			child := path.Join(rel, name)
			if !ValidPath(child, false) {
				continue
			}

			if err := chmodChild(ctx, dir, name, child, mode, remaining); err != nil {
				return err
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return chmodTreeIOError()
		}
	}

	if ctx.Err() != nil {
		return chmodTreeLimitError()
	}

	if err := dir.Chmod(mode); err != nil {
		return chmodTreeIOError()
	}

	return nil
}

// Stay beneath the pinned directory without traversing links or nested mounts,
// including same-device bind mounts. Fail closed without kernel support.
func openWithinMount(dirFD int, name string, flags uint64) (int, error) {
	return unix.Openat2(dirFD, name, &unix.OpenHow{Flags: flags | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
}

func chmodChild(ctx context.Context, dir *os.File, name, rel string, mode fs.FileMode, remaining *int) error {
	// Pin first, then inspect the exact inode we will chmod. Never open a device
	// or follow a game-controlled link, even when names change during the walk.
	fd, err := openWithinMount(int(dir.Fd()), name, unix.O_PATH)
	if errors.Is(err, unix.EXDEV) {
		return nil
	}

	if err != nil {
		return chmodTreeIOError()
	}

	defer func() { _ = unix.Close(fd) }()

	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return chmodTreeIOError()
	}

	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		if model.FolderDepth(rel) > model.MaxFolderDepth {
			return chmodTreeLimitError()
		}

		childFD, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return chmodTreeIOError()
		}

		child := os.NewFile(uintptr(childFD), name)
		defer func() { _ = child.Close() }()

		return chmodDirectory(ctx, child, rel, mode, remaining)
	case unix.S_IFREG:
		if st.Nlink == 1 {
			if err := os.Chmod("/proc/self/fd/"+strconv.Itoa(fd), mode); err != nil {
				return chmodTreeIOError()
			}
		}
	}

	return nil
}

func chmodTreeIOError() error {
	return Failure(model.FileIO, "Could not finish changing permissions. Some items may already have changed.")
}

func chmodTreeLimitError() error {
	return Failure(model.FileLimitExceeded, "Recursive permission limit reached. Some items may already have changed. Try a smaller folder.")
}
