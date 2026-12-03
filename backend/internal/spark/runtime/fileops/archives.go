package fileops

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/archive"
	"campfire/internal/spark/runtime/fileops/archivemanifest"
)

func archiveSources(root *os.Root, q model.FileRequest) ([]string, error) {
	sources := []string{q.Path}
	if len(q.Paths) > 0 {
		if q.Operation != model.FileOperationCompress || len(q.Paths) > 1000 {
			return nil, Failure(model.FileInvalid, "Select at most 1,000 archive items.")
		}

		sources = q.Paths

		seen := make(map[string]bool, len(sources))
		for _, source := range sources {
			if !ValidPath(source, false) || path.Dir(source) != q.Path || seen[source] {
				return nil, Failure(model.FileInvalid, "Select distinct items from the current directory.")
			}

			seen[source] = true
		}
	}

	for _, source := range sources {
		if source == q.Destination || strings.HasPrefix(q.Destination, source+"/") {
			return nil, Failure(model.FileInvalid, "Choose a destination outside the selected items.")
		}

		if err := ContainedPath(root, source, false); err != nil {
			return nil, err
		}
	}

	return sources, nil
}

// Fresh extraction is intentionally direct: successful members and an unfinished
// file remain after cancellation, just as in the interactive merge path.
func (m *Manager) extractNewDirectory(ctx context.Context, d model.Deployment, root *os.Root, q model.FileRequest) (model.FileResult, error) {
	result := model.FileResult{ServerID: q.ServerID, Path: q.Destination}
	if err := ctx.Err(); err != nil {
		return result, err
	}

	if _, err := archiveSources(root, q); err != nil {
		return result, err
	}

	target, err := publishEmptyDirectory(ctx, root, q.Destination)
	if err != nil {
		return result, err
	}
	defer func() { _ = target.Close() }()

	defer m.ArchiveChanged(d.ServerID, q.Destination) // also invalidate on partial extraction

	if err := m.ownExtractionDirectory(target, d, "."); err != nil {
		return result, err
	}

	if err := m.extractFiles(ctx, d, root, target, q.Path); err != nil {
		return result, ArchiveFailure(err)
	}

	return result, nil
}

// ArchiveFailure preserves actionable file errors and normalizes decoder failures.
func ArchiveFailure(err error) error {
	var failure *model.FileError
	if errors.As(err, &failure) {
		return err
	}

	if errors.Is(err, syscall.EDQUOT) {
		return Failure(model.FileLimitExceeded, "Archive contents exceed the server disk allocation.")
	}

	return Failure(model.FileIO, "Archive operation failed. Check the archive, disk allocation and Spark logs.")
}

func (m *Manager) compressFiles(ctx context.Context, d model.Deployment, root *os.Root, sources []string, file *os.File, destination string) error {
	output := &limitedArchiveWriter{Writer: file}

	encoder, err := archive.NewWriter(ctx, output, destination)
	if err != nil {
		return err
	}

	var total int64

	count := 0

	for _, source := range sources {
		err = fs.WalkDir(root.FS(), source, func(name string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}

			if err := ctx.Err(); err != nil {
				return err
			}

			if ReservedPath(name) {
				if entry.IsDir() {
					return fs.SkipDir
				}

				return nil
			}

			if name == "." {
				return nil
			}

			count++
			if count > archiveEntryLimit || !ValidPath(name, false) {
				return Failure(model.FileLimitExceeded, "Archives are limited to 100,000 entries.")
			}

			if err := ContainedPath(root, name, false); err != nil {
				return err
			}

			input, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
			if err != nil {
				return err
			}

			defer func() { _ = input.Close() }()

			info, err := input.Stat()
			if err != nil {
				return err
			}

			if !info.IsDir() && !info.Mode().IsRegular() {
				return Failure(model.FileInvalid, "Archives cannot contain links or special files.")
			}

			total += info.Size()
			if total > model.FileTransferLimit {
				return Failure(model.FileLimitExceeded, "Archive contents exceed 100 GiB.")
			}

			member := archive.Entry{Name: name, Size: info.Size(), Mode: info.Mode(), Modified: info.ModTime()}
			if source != "." {
				member.Name = strings.TrimPrefix(name, path.Dir(source)+"/")
			}

			if info.IsDir() {
				member.Size = 0
			}

			if err := encoder.WriteHeader(member); err != nil {
				return err
			}

			if info.Mode().IsRegular() {
				_, err = io.CopyN(encoder, contextReader{ctx, input}, info.Size())
			}

			return err
		})
		if err != nil {
			break
		}
	}

	closeArchive := encoder.Close()

	if err != nil {
		return err
	}

	if closeArchive != nil {
		return closeArchive
	}

	if err := m.FileOwner(file, d.Ember.User); err != nil {
		return err
	}

	return file.Sync()
}

func (m *Manager) extractFiles(ctx context.Context, d model.Deployment, root, target *os.Root, source string) error {
	input, err := root.OpenFile(source, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()

	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return Failure(model.FileInvalid, "Select a regular archive file.")
	}

	if info.Size() > model.FileTransferLimit {
		return Failure(model.FileLimitExceeded, "Archive exceeds 100 GiB.")
	}

	allocation, err := newArchiveAllocation(ctx, root.Name(), m.LogicalDiskLimitMB(d.Configuration.DiskMB))
	if err != nil {
		return err
	}

	members := archivemanifest.NewMembers(archiveEntryLimit, model.FileTransferLimit)
	mkdir := func(name string) error {
		if err := target.MkdirAll(name, 0700); err != nil {
			return err
		}

		for current := name; current != "."; current = path.Dir(current) {
			if err := m.ownExtractionDirectory(target, d, current); err != nil {
				return err
			}
		}

		return nil
	}
	unpack := func(entry archive.Entry, reader io.Reader) error {
		name, size, mode := entry.Name, entry.Size, entry.Mode

		if err := ctx.Err(); err != nil {
			return err
		}

		name, err := members.Accept(name, size, mode)
		if err != nil || name == "" {
			return err
		}

		if mode.IsDir() {
			return mkdir(name)
		}

		if err := allocation.reserve(ctx, root.Name(), 0, size); err != nil {
			return err
		}

		if err := mkdir(path.Dir(name)); err != nil {
			return err
		}

		file, err := target.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}

		defer func() { _ = file.Close() }()

		if err := m.FileOwner(file, d.Ember.User); err != nil {
			return err
		}

		if _, err := io.CopyN(file, contextReader{ctx, reader}, size); err != nil {
			return err
		}

		if err := file.Chmod(ImportedMode(mode)); err != nil {
			return err
		}

		return file.Sync()
	}

	return ReadArchive(ctx, input, source, unpack)
}
