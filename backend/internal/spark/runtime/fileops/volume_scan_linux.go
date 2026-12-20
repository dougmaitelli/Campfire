package fileops

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func (w *volumeSizeWalk) entry(dir *os.File, name string) (*os.File, error) {
	var (
		fd  int
		err error
	)
	if w.legacyMount == "" {
		fd, err = openWithinMount(int(dir.Fd()), name, pinFlags)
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
		fd, err = unix.Openat(int(dir.Fd()), name, pinFlags|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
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
