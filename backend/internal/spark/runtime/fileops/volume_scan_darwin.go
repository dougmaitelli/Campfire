package fileops

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Unlike O_PATH, O_EVTONLY requires read permission. Account for regular
// files from a single no-follow lookup, even for mode-000 saves. Only open
// directories, checking their mount and identity before descending.
func (w *volumeSizeWalk) entry(dir *os.File, name string) (*os.File, error) {
	var stat unix.Stat_t

	err := unix.Fstatat(int(dir.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		switch stat.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			return nil, w.visit(stat.Size)
		case unix.S_IFDIR:
			var child *os.File

			child, err = openPinnedNode(dir, name, unix.O_DIRECTORY|unix.O_RDONLY)
			if err == nil {
				if err := verifyPin(int(child.Fd()), &stat); err != nil {
					_ = child.Close()

					return nil, err
				}

				return child, nil
			}
		}
	}

	if errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ENOENT) && (w.ignoreVanished || dir == w.root && generatedStage(name, UploadStagingPrefix)) {
		return nil, nil
	}

	return nil, err
}
