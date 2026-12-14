package fileops

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// WalkVolumeFileSizes visits each regular file name on the pinned volume,
// including private names and hard links. It never opens a file for reading.
// A live scan may ignore names removed since readdir. Even on a stopped
// volume Spark can expire its own upload staging files at the root.
func WalkVolumeFileSizes(ctx context.Context, root *os.File, ignoreVanished bool, visit func(int64) error) error {
	w := volumeSizeWalk{root: root, ignoreVanished: ignoreVanished, visit: visit}
	return w.directory(ctx, root)
}

type volumeSizeWalk struct {
	root           *os.File
	ignoreVanished bool
	visit          func(int64) error
	legacyMount    string // mount ID if openat2 is unavailable
}

func (w *volumeSizeWalk) directory(ctx context.Context, dir *os.File) error {
	for {
		names, readErr := dir.Readdirnames(64)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}

			child, err := w.entry(dir, name)
			if err != nil {
				return err
			}

			if child != nil {
				err := w.directory(ctx, child)
				_ = child.Close()

				if err != nil {
					return err
				}
			}
		}

		if errors.Is(readErr, io.EOF) || (w.ignoreVanished && dir != w.root && errors.Is(readErr, os.ErrNotExist)) {
			return ctx.Err()
		}

		if readErr != nil {
			return readErr
		}
	}
}

func (w *volumeSizeWalk) entry(dir *os.File, name string) (*os.File, error) {
	var (
		fd  int
		err error
	)
	if w.legacyMount == "" {
		fd, err = openWithinMount(int(dir.Fd()), name, unix.O_PATH)
		if errors.Is(err, unix.EXDEV) {
			return nil, nil
		}

		if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
			w.legacyMount, err = fileMountID(w.root)
			if err != nil {
				return nil, err
			}
		}
	}

	// name is a single readdir component. Without openat2, compare mount
	// IDs on pinned descriptors, which also distinguishes same-device binds.
	if w.legacyMount != "" {
		fd, err = unix.Openat(int(dir.Fd()), name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	}

	if err != nil {
		if errors.Is(err, unix.ENOENT) && (w.ignoreVanished || dir == w.root && generatedStage(name, UploadStagingPrefix)) {
			return nil, nil
		}

		return nil, err
	}

	if w.legacyMount != "" {
		pin := os.NewFile(uintptr(fd), name)
		defer func() { _ = pin.Close() }()

		mount, err := fileMountID(pin)
		if err != nil || mount != w.legacyMount {
			return nil, err
		}
	} else {
		defer func() { _ = unix.Close(fd) }()
	}

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}

	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		return nil, w.visit(st.Size)
	case unix.S_IFDIR:
		// Reopen the exact inode we inspected, not its mutable name.
		childFD, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			if w.ignoreVanished && errors.Is(err, unix.ENOENT) {
				return nil, nil
			}

			return nil, err
		}

		return os.NewFile(uintptr(childFD), name), nil
	}

	return nil, nil
}
