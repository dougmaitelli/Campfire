package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"campfire/internal/shared/model"

	"golang.org/x/sys/unix"
)

const searchEntryLimit = 10000

// Open one component at a time without following links, including when a game
// renames a directory while a search is in progress.
func openSearchDir(parent *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}

	return os.NewFile(uintptr(fd), name), nil
}

func searchFiles(ctx context.Context, root *os.Root, q model.FileRequest, result model.FileResult) (model.FileResult, error) {
	if !q.ValidSearchQuery() {
		if q.SearchContents {
			return result, Failure(model.FileInvalid, "Enter a single line of search text (up to 255 bytes).")
		}

		return result, Failure(model.FileInvalid, "Enter a filename or part of one, not a path.")
	}

	dir, err := root.Open(".")
	if err != nil {
		return result, Failure(model.FileIO, "Could not open the game directory.")
	}

	if q.Path != "." {
		for _, part := range strings.Split(q.Path, "/") {
			child, err := openSearchDir(dir, part)
			_ = dir.Close()

			if err != nil {
				return result, Failure(model.FileNotFound, "Directory not found.")
			}

			dir = child
		}
	}

	defer func() { _ = dir.Close() }()

	return scanFileTree(ctx, dir, q, result, searchEntryLimit, model.MaxFolderDepth-model.FolderDepth(q.Path), time.Now().Add(2*time.Second))
}

func scanFileTree(ctx context.Context, dir *os.File, q model.FileRequest, result model.FileResult, entryLimit, depthLimit int, deadline time.Time) (model.FileResult, error) {
	query := strings.ToLower(q.Query)
	visited := 0

	var budget model.ContentSearchBudget

	scanCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	var walk func(*os.File, string, int) bool

	walk = func(folder *os.File, prefix string, depth int) bool {
		for {
			if scanCtx.Err() != nil {
				result.Incomplete = true
				return false
			}

			names, readErr := folder.Readdirnames(64)
			for _, name := range names {
				if visited >= entryLimit || scanCtx.Err() != nil {
					result.Incomplete = true
					return false
				}

				visited++

				rel := path.Join(prefix, name)
				if !ValidPath(path.Join(q.Path, rel), false) {
					continue
				}

				var stat unix.Stat_t
				if err := unix.Fstatat(int(folder.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
					result.Incomplete = true
					continue
				}

				switch stat.Mode & unix.S_IFMT {
				case unix.S_IFDIR:
					if depth >= depthLimit {
						result.Incomplete = true
						continue
					}

					child, err := openSearchDir(folder, name)
					if err != nil {
						result.Incomplete = true
						continue
					}

					more := walk(child, rel, depth+1)
					_ = child.Close()

					if !more {
						return false
					}
				case unix.S_IFREG:
					var match *model.FileContentMatch

					if q.SearchContents {
						if !budget.Admit(stat.Size) {
							result.Incomplete = true
							continue
						}

						var partial bool

						match, partial = searchFileContent(scanCtx, folder, name, stat, query)
						result.Incomplete = result.Incomplete || partial

						if match == nil {
							continue
						}
					} else if !strings.Contains(strings.ToLower(name), query) {
						continue
					}

					if len(result.Entries) == model.FileSearchResultLimit {
						result.Incomplete = true
						return false
					}

					result.Entries = append(result.Entries, model.FileEntry{Match: match, Name: rel, Kind: model.FileKindFile, Mode: rawMode(&stat) & 0777, Size: stat.Size, ModifiedAt: time.Unix(0, stat.Mtim.Nano()).UTC()})
				}
			}

			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					result.Incomplete = true
				}

				return true
			}
		}
	}
	walk(dir, "", 0)

	if scanCtx.Err() != nil {
		result.Incomplete = true
	}

	sort.Slice(result.Entries, func(i, j int) bool { return result.Entries[i].Name < result.Entries[j].Name })

	return result, ctx.Err()
}
