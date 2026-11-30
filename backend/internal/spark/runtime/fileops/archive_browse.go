package fileops

import (
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/archivemanifest"
	"context"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func browseArchive(ctx context.Context, root *os.Root, q model.FileRequest) (model.FileResult, error) {
	result := model.FileResult{ServerID: q.ServerID, Path: q.Path}

	dir, err := root.Open(".")
	if err != nil {
		return result, Failure(model.FileIO, "Could not open the game directory.")
	}

	parts := strings.Split(q.Path, "/")
	for _, part := range parts[:len(parts)-1] {
		child, err := openSearchDir(dir, part)
		_ = dir.Close()

		if err != nil {
			return result, Failure(model.FileNotFound, "Directory not found.")
		}

		dir = child
	}

	defer func() { _ = dir.Close() }()

	f, before, err := openPinnedRegular(dir, parts[len(parts)-1])
	if err != nil {
		return result, Failure(model.FileInvalid, "Select a regular archive file.")
	}

	defer func() { _ = f.Close() }()

	entries, err := archivemanifest.List(ctx, f, before.Size, q.Path)
	if err != nil {
		return result, err
	}

	var after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &after) != nil || after.Ctim != before.Ctim || after.Size != before.Size {
		return result, Failure(model.FileConflict, "Archive changed while browsing. Reopen it to try again.")
	}

	result.Entries = entries

	return result, nil
}
