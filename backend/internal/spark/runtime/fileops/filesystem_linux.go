package fileops

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

const pinFlags = unix.O_PATH

// Reject symlinks and nested mounts, including same-device bind mounts.
func openWithinMount(dirFD int, name string, flags uint64) (int, error) {
	return unix.Openat2(dirFD, name, &unix.OpenHow{Flags: flags | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
}

func pinnedPath(fd int) string { return "/proc/self/fd/" + strconv.Itoa(fd) }

func canAccessPin(fd int) bool {
	_, err := os.Stat(pinnedPath(fd))

	return err == nil
}

func chmodPinned(fd int, mode uint32) error { return unix.Chmod(pinnedPath(fd), mode) }

func reopenPinned(_ int, _ string, fd int) (*os.File, error) {
	return os.Open(pinnedPath(fd))
}

// Older kernels lack openat2. A retirement name is one component, so a
// no-follow open and comparison of mount IDs also excludes bind mounts.
func pinRetiredDir(parent *os.File, name string) (*os.File, error) {
	pin, err := openPinnedNode(parent, name, pinFlags|unix.O_DIRECTORY)
	if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EPERM) {
		return pin, err
	}

	parentMount, err := fileMountID(parent)
	if err != nil {
		return nil, err
	}

	fd, err := unix.Openat(int(parent.Fd()), name, pinFlags|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}

	pin = os.NewFile(uintptr(fd), name)

	childMount, err := fileMountID(pin)
	if err != nil || childMount != parentMount {
		_ = pin.Close()

		if err != nil {
			return nil, err
		}

		return nil, unix.EXDEV
	}

	return pin, nil
}

func rawMode(stat *unix.Stat_t) uint32 { return stat.Mode }

func changeTime(stat *syscall.Stat_t) syscall.Timespec { return stat.Ctim }

func unlinkIsDirectory(err error) bool { return errors.Is(err, unix.EISDIR) }
