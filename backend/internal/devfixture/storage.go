//go:build !production

package devfixture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"campfire/internal/spark/runtime/fileops"

	"golang.org/x/sys/unix"
)

// ErrWorldInUse means another process or runtime still owns this world.
var ErrWorldInUse = errors.New("mock world is in use; stop the running instance first")

// DirectoryLease holds a kernel lock on the directory itself; crashes release it
// without leaving a stale lock file in the world's identity or seed data.
type DirectoryLease struct {
	file *os.File
}

// Path is the absolute path covered by the lease.
func (l *DirectoryLease) Path() string { return l.file.Name() }

// Close releases the lease.
func (l *DirectoryLease) Close() { _ = l.file.Close() }

// LockDirectory locks an existing directory without following a final symlink.
// A shared lease on the containing world permits independent Spark roots but
// excludes a panel startup or reset, both of which need the whole directory.
func LockDirectory(path string, shared bool) (_ *DirectoryLease, err error) {
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	dir, err := os.OpenFile(path, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}

	defer func() {
		if err != nil {
			_ = dir.Close()
		}
	}()

	mode := unix.LOCK_EX
	if shared {
		mode = unix.LOCK_SH
	}

	if err := unix.Flock(int(dir.Fd()), mode|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("%s: %w", path, ErrWorldInUse)
		}

		return nil, err
	}

	// A reset could have removed this inode after open but before flock.
	// Never use a lease on the detached inode to access a new world by path.
	held, err := dir.Stat()
	if err != nil {
		return nil, err
	}

	current, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}

	if !os.SameFile(held, current) {
		return nil, fmt.Errorf("mock world directory %s was replaced", path)
	}

	return &DirectoryLease{file: dir}, nil
}

// RemoveWorldDirectory removes a detached, privately owned fixture directory.
// Game permissions can forbid traversal even for the user who owns the files.
func RemoveWorldDirectory(dir string) error {
	return fileops.RemoveRetiredTree(context.Background(), filepath.Clean(dir))
}
