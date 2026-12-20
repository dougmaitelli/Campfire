package fileops

import (
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/diskusage"
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type usageDirectory struct{ *os.File }

func (d usageDirectory) Names(n int) ([]string, error) { return d.Readdirnames(n) }
func (d usageDirectory) Inspect(name string) (model.FileEntry, diskusage.Directory, error) {
	var e model.FileEntry

	fd, err := openWithinMount(int(d.Fd()), name, pinFlags)
	if errors.Is(err, unix.EXDEV) {
		return e, nil, nil
	}

	if err != nil {
		return e, nil, err
	}

	defer func() { _ = unix.Close(fd) }()

	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return e, nil, err
	}

	e.Mode = rawMode(&stat) & 0777

	e.ModifiedAt = time.Unix(0, stat.Mtim.Nano()).UTC()
	switch stat.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		e.Kind = model.FileKindFile
		e.Size = stat.Size
	case unix.S_IFDIR:
		e.Kind = model.FileKindDirectory

		child, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err == nil {
			return e, usageDirectory{os.NewFile(uintptr(child), name)}, nil
		}
	}

	return e, nil, nil
}

func scanDiskUsage(ctx context.Context, root *os.Root, q model.FileRequest) (model.FileResult, error) {
	dir, err := root.Open(".")
	if err != nil {
		return model.FileResult{}, scanOpenFailure(err, "Select a folder to measure.")
	}

	for _, name := range strings.Split(q.Path, "/") {
		fd, err := openWithinMount(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
		_ = dir.Close()

		if errors.Is(err, unix.EXDEV) {
			return model.FileResult{}, Failure(model.FileInvalid, "Cannot scan across a mount boundary.")
		}

		if err != nil {
			return model.FileResult{}, scanOpenFailure(err, "Select a folder to measure.")
		}

		dir = os.NewFile(uintptr(fd), name)
	}

	defer func() { _ = dir.Close() }()

	return diskusage.Scan(ctx, q, usageDirectory{dir})
}
