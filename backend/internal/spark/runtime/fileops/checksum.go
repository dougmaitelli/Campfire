package fileops

import (
	"campfire/internal/shared/model"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Open the parent one directory at a time, without following symbolic links.
func openDataParent(root *os.Root, path string) (*os.File, string, error) {
	if !ValidPath(path, false) {
		return nil, "", os.ErrInvalid
	}

	dir, err := root.Open(".")
	if err != nil {
		return nil, "", err
	}

	parts := strings.Split(path, "/")
	for _, part := range parts[:len(parts)-1] {
		child, err := openSearchDir(dir, part)
		_ = dir.Close()

		if err != nil {
			return nil, "", err
		}

		dir = child
	}

	return dir, parts[len(parts)-1], nil
}

func openDataRegular(root *os.Root, path string) (*os.File, unix.Stat_t, error) {
	dir, name, err := openDataParent(root, path)
	if err != nil {
		return nil, unix.Stat_t{}, err
	}
	defer func() { _ = dir.Close() }()

	return openPinnedRegular(dir, name)
}

func scanOpenFailure(err error, invalid string) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Failure(model.FileNotFound, "File or directory not found.")
	case errors.Is(err, os.ErrInvalid), errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR):
		return Failure(model.FileInvalid, invalid)
	default:
		return Failure(model.FileIO, "Could not open the file for reading.")
	}
}

func checksumFile(ctx context.Context, root *os.Root, q model.FileRequest) (model.FileResult, error) {
	result := model.FileResult{ServerID: q.ServerID, Path: q.Path}

	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	f, before, err := openDataRegular(root, q.Path)
	if err != nil {
		return result, scanOpenFailure(err, "Select a regular file to calculate a checksum.")
	}

	defer func() { _ = f.Close() }()

	digest, err := checksumOpened(ctx, root, q.Path, f, before)
	result.SHA256 = digest

	return result, err
}

func checksumOpened(ctx context.Context, root *os.Root, path string, f io.Reader, before unix.Stat_t) (string, error) {
	if before.Size > model.FileTransferLimit {
		return "", Failure(model.FileLimitExceeded, "Checksums are limited to files of at most 100 GiB.")
	}

	h := sha256.New()

	// Accept only actual EOF at the advertised size. Read at most one extra
	// byte so an underreported size (including zero) cannot yield a prefix hash.
	n, err := io.Copy(h, io.LimitReader(contextReader{ctx, f}, before.Size+1))

	if ctx.Err() != nil {
		return "", Failure(model.FileBusy, "Checksum calculation stopped before completion.")
	}

	if err != nil {
		return "", Failure(model.FileIO, "Could not read the entire file for its checksum.")
	}

	if n != before.Size || !sameChecksumSource(root, path, before) {
		return "", Failure(model.FileConflict, "File changed while calculating its checksum. Try again.")
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// Check the current pathname as well as the original inode metadata: uploads
// can atomically replace a file while the descriptor being hashed remains valid.
func sameChecksumSource(root *os.Root, path string, before unix.Stat_t) bool {
	f, after, err := openDataRegular(root, path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	return before.Dev == after.Dev && before.Ino == after.Ino && before.Ctim == after.Ctim && before.Mtim == after.Mtim && before.Size == after.Size
}
