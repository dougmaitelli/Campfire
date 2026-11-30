// Package archivemanifest validates archive members and builds read-only manifests without filesystem access.
package archivemanifest

import (
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/archive"
	"context"
	"errors"
	"io"
	"math"
	"path"
	"slices"
	"strings"
	"time"
)

// List builds a bounded read-only manifest, including implied parent
// directories. Member paths are display data, never server file operations.
func List(ctx context.Context, source io.ReaderAt, size int64, name string) ([]model.FileEntry, error) {
	const maxEntries = 1000

	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	members := NewMembers(maxEntries, math.MaxInt64)
	entries := make(map[string]model.FileEntry)
	namesBytes := 0
	add := func(name string, kind model.FileKind, size int64) error {
		if existing, ok := entries[name]; ok {
			if existing.Kind != kind {
				return failure(model.FileInvalid, "Archive uses the same path as both a file and a directory.")
			}

			return nil
		}

		namesBytes += len(name)
		if len(entries) >= maxEntries || namesBytes > 128<<10 {
			return failure(model.FileLimitExceeded, "Archive listing exceeds the browsing limit.")
		}

		entries[name] = model.FileEntry{Name: name, Kind: kind, Size: size}

		return nil
	}

	err := archive.Inspect(ctx, source, size, name, maxEntries, func(e archive.Entry) error {
		n, err := members.Accept(e.Name, e.Size, e.Mode)
		if err != nil || n == "" {
			return err
		}

		if model.FolderDepth(path.Dir(n)) > model.MaxFolderDepth {
			return failure(model.FileLimitExceeded, "Archive folder is too deep.")
		}

		kind := model.FileKindFile
		if e.Mode.IsDir() {
			kind = model.FileKindDirectory
		}

		if err := add(n, kind, e.Size); err != nil {
			return err
		}

		for parent := path.Dir(n); parent != "."; parent = path.Dir(parent) {
			if err := add(parent, model.FileKindDirectory, 0); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil || ctx.Err() != nil {
		var ferr *model.FileError
		if ctx.Err() != nil || errors.As(err, &ferr) && ferr.Code == model.FileLimitExceeded {
			return nil, failure(model.FileLimitExceeded, "Archive exceeds the browsing limits.")
		}

		return nil, failure(model.FileInvalid, "Cannot browse this archive. It is invalid, unsafe, encrypted, or unsupported.")
	}

	out := make([]model.FileEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, e)
	}

	slices.SortFunc(out, func(a, b model.FileEntry) int { return strings.Compare(a.Name, b.Name) })

	return out, nil
}
