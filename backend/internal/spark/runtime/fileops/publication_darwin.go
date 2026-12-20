package fileops

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// Darwin duplicates the descriptor when opening /dev/fd/N. Unlike procfs,
// it does not support resolving child names beneath that path.
const publicationFDPath = "/dev/fd/%d"

func renameNoReplaceAt(fromFD int, from string, toFD int, to string) error {
	return unix.RenameatxNp(fromFD, from, toFD, to, unix.RENAME_EXCL)
}

func mountID(fd int) (unix.Fsid, error) {
	var fs unix.Statfs_t

	err := unix.Fstatfs(fd, &fs)

	return fs.Fsid, err
}

func fileMountID(f *os.File) (string, error) {
	id, err := mountID(int(f.Fd()))
	if err != nil {
		return "", err
	}

	return fmt.Sprint(id.Val), nil
}
