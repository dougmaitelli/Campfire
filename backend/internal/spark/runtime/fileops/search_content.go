package fileops

import (
	"context"
	"io"
	"os"
	"strconv"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

// Pin and verify the regular inode before opening it for reading: a concurrent
// rename must not redirect a content scan to a symlink, FIFO or device.
func searchFileContent(ctx context.Context, dir *os.File, name string, stat unix.Stat_t, query string) (*model.FileContentMatch, bool) {
	if ctx.Err() != nil {
		return nil, true
	}

	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, true
	}

	defer func() { _ = unix.Close(fd) }()

	var pinned unix.Stat_t
	if unix.Fstat(fd, &pinned) != nil || pinned.Mode&unix.S_IFMT != unix.S_IFREG || pinned.Dev != stat.Dev || pinned.Ino != stat.Ino || pinned.Size != stat.Size {
		return nil, true
	}

	if ctx.Err() != nil {
		return nil, true
	}

	f, err := os.Open("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil {
		return nil, true
	}

	defer func() { _ = f.Close() }()

	data := make([]byte, int(stat.Size))
	if err := readContentChunks(ctx, f, data); err != nil {
		return nil, true
	}

	var after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &after) != nil || after.Size != pinned.Size || after.Ctim != pinned.Ctim {
		return nil, true
	}

	if ctx.Err() != nil {
		return nil, true
	}

	return model.FirstContentMatch(string(data), query), false
}

// A kernel read may itself block. Keep ownership of the scan until it returns,
// then check cancellation before issuing another read or processing the data.
func readContentChunks(ctx context.Context, src io.Reader, dst []byte) error {
	for len(dst) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}

		n, err := src.Read(dst[:min(len(dst), 32<<10)])

		dst = dst[n:]
		if err != nil && (err != io.EOF || len(dst) != 0) {
			return err
		}

		if n == 0 {
			return io.ErrNoProgress
		}
	}

	return ctx.Err()
}
