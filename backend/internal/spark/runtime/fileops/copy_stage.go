package fileops

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"strings"

	"campfire/internal/spark/runtime/fileops/gamepath"

	"golang.org/x/sys/unix"
)

// Keep unpublished data on the game volume (including its quota), but behind
// a Spark-owned 0700 directory. Game processes can rename the wrapper in the
// volume root; never reopen it by name to publish or recursively remove data.
type copyStage struct {
	dir  *os.File
	name string // The private payload uses the same random basename as its wrapper.
}

func createCopyStage(base *os.File) (*copyStage, error) {
	name := gamepath.CopyStagingPrefix + rand.Text()
	if err := unix.Mkdirat(int(base.Fd()), name, 0700); err != nil {
		return nil, err
	}

	stage, err := openCopyStage(base, name)
	if err != nil {
		return nil, err
	}

	if _, err := stage.dir.Readdirnames(1); !errors.Is(err, io.EOF) {
		_ = stage.dir.Close()
		return nil, os.ErrExist
	}

	return stage, nil
}

func openCopyStage(base *os.File, name string) (*copyStage, error) {
	id, ok := strings.CutPrefix(name, gamepath.CopyStagingPrefix)
	if !ok || len(id) < 20 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return nil, os.ErrInvalid
	}

	dir, err := openCopyNode(base, name, unix.O_DIRECTORY|unix.O_RDONLY)
	if err != nil {
		return nil, err
	}

	var info unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &info); err != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&07777 != 0700 {
		_ = dir.Close()
		return nil, os.ErrPermission
	}

	return &copyStage{dir: dir, name: name}, nil
}

func (s *copyStage) close(base *os.File) {
	defer func() { _ = s.dir.Close() }()
	// Only remove our randomly named payload under the verified private parent.
	// Never perform recursive cleanup through a path in the game-writable root.
	_ = unlinkEntry(context.Background(), int(s.dir.Fd()), s.name, "", 0)

	var pinned, current unix.Stat_t
	if unix.Fstat(int(s.dir.Fd()), &pinned) == nil && unix.Fstatat(int(base.Fd()), s.name, &current, unix.AT_SYMLINK_NOFOLLOW) == nil && pinned.Dev == current.Dev && pinned.Ino == current.Ino {
		_ = unix.Unlinkat(int(base.Fd()), s.name, unix.AT_REMOVEDIR)
	}
}
