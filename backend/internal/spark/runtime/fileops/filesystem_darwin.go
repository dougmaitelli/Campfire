package fileops

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Inspect the final entry itself, including symlinks, without reading its data
// or waiting for a writer on a FIFO. Directory traversal never follows links.
const pinFlags = unix.O_EVTONLY | unix.O_NONBLOCK | unix.O_SYMLINK

// Darwin has no openat2. Pin each component before looking up the next one,
// checking the mounted filesystem even for intermediate directories.
func openWithinMount(dirFD int, name string, flags uint64) (int, error) {
	mount, err := mountID(dirFD)
	if err != nil {
		return -1, err
	}

	parent := dirFD

	for {
		part, rest, more := strings.Cut(name, "/")
		if part == "" || part == ".." {
			if parent != dirFD {
				_ = unix.Close(parent)
			}

			return -1, unix.EXDEV
		}

		mode := int(flags)
		if more {
			mode = unix.O_SEARCH
		}

		// O_NOFOLLOW rejects even an O_SYMLINK inspection on Darwin.
		if mode&unix.O_SYMLINK == 0 {
			mode |= unix.O_NOFOLLOW
		}

		fd, err := unix.Openat(parent, part, mode|unix.O_CLOEXEC, 0)
		if parent != dirFD {
			_ = unix.Close(parent)
		}

		if err != nil {
			return -1, err
		}

		id, err := mountID(fd)
		if err != nil || id != mount {
			_ = unix.Close(fd)

			if err != nil {
				return -1, err
			}

			return -1, unix.EXDEV
		}

		if !more {
			return fd, nil
		}

		parent, name = fd, rest
	}
}

func canAccessPin(fd int) bool { return unix.Fstat(fd, &unix.Stat_t{}) == nil }

func chmodPinned(fd int, mode uint32) error { return unix.Fchmod(fd, mode) }

// An event-only descriptor cannot read data. Reopen beneath the same parent
// and verify the pinned inode before using the readable descriptor.
func reopenPinned(parent int, name string, pin int) (*os.File, error) {
	var before unix.Stat_t
	if err := unix.Fstat(pin, &before); err != nil {
		return nil, err
	}

	fd, err := openWithinMount(parent, name, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return nil, err
	}

	if err := verifyPin(fd, &before); err != nil {
		_ = unix.Close(fd)

		return nil, err
	}

	return os.NewFile(uintptr(fd), name), nil
}

func verifyPin(fd int, before *unix.Stat_t) error {
	var after unix.Stat_t
	if err := unix.Fstat(fd, &after); err != nil {
		return err
	}

	if after.Dev != before.Dev || after.Ino != before.Ino {
		return unix.ESTALE
	}

	return nil
}

// Darwin cannot pin an unreadable directory. Only in a fenced, retired tree,
// restore access to a single owned directory relative to its pinned parent.
// Never follow a replacement link or descend unless the same inode was opened.
func pinRetiredDir(parent *os.File, name string) (*os.File, error) {
	pin, err := openPinnedNode(parent, name, pinFlags|unix.O_DIRECTORY)
	if !errors.Is(err, unix.EACCES) {
		return pin, err
	}

	fd := int(parent.Fd())

	var base, child unix.Stat_t
	if err := unix.Fstat(fd, &base); err != nil {
		return nil, err
	}

	if err := unix.Fstatat(fd, name, &child, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}

	if child.Dev != base.Dev {
		return nil, unix.EXDEV
	}

	if child.Mode&unix.S_IFMT != unix.S_IFDIR || child.Uid != uint32(os.Geteuid()) {
		return nil, unix.EACCES
	}

	if err := unix.Fchmodat(fd, name, rawMode(&child)&07777|0700, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}

	pin, err = openPinnedNode(parent, name, pinFlags|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}

	if err := verifyPin(int(pin.Fd()), &child); err != nil {
		_ = pin.Close()

		return nil, err
	}

	return pin, nil
}

func rawMode(stat *unix.Stat_t) uint32 { return uint32(stat.Mode) }

func changeTime(stat *syscall.Stat_t) syscall.Timespec { return stat.Ctimespec }

// Darwin returns EPERM for unlinkat on a directory. The caller opens the
// entry with O_DIRECTORY and O_NOFOLLOW before it can descend.
func unlinkIsDirectory(err error) bool {
	return errors.Is(err, unix.EPERM) || errors.Is(err, unix.EISDIR)
}
