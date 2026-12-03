package fileops

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func openPinnedNode(parent *os.File, name string, flags uint64) (*os.File, error) {
	fd, err := openWithinMount(int(parent.Fd()), name, flags)
	if err != nil {
		return nil, err
	}

	return os.NewFile(uintptr(fd), name), nil
}

// Archive creation predates openat2. On older or filtered kernels pin each
// directory without following links and compare mount IDs (not device IDs:
// same-device bind mounts must also be rejected).
func openPublicationDir(base *os.File, rel string) (*os.File, error) {
	dir, err := openPinnedNode(base, rel, unix.O_RDONLY|unix.O_DIRECTORY)
	if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EPERM) {
		return dir, err
	}

	return walkPublicationDir(base, rel)
}

func walkPublicationDir(base *os.File, rel string) (*os.File, error) {
	if !ValidPath(rel, true) && (!IsStagingName(rel) || strings.Contains(rel, "/")) {
		return nil, os.ErrInvalid
	}

	mnt, err := fileMountID(base)
	if err != nil {
		return nil, err
	}

	parent := base
	for _, part := range strings.Split(rel, "/") {
		child, err := openSearchDir(parent, part)
		if parent != base {
			_ = parent.Close()
		}

		if err != nil {
			return nil, err
		}

		id, err := fileMountID(child)
		if err != nil || id != mnt {
			_ = child.Close()

			if err != nil {
				return nil, err
			}

			return nil, unix.EXDEV
		}

		parent = child
	}

	return parent, nil
}

func fileMountID(f *os.File) (string, error) {
	info, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", f.Fd()))
	if err != nil {
		return "", err
	}

	for line := range strings.SplitSeq(string(info), "\n") {
		if id, ok := strings.CutPrefix(line, "mnt_id:"); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id), nil
		}
	}

	return "", os.ErrInvalid
}
