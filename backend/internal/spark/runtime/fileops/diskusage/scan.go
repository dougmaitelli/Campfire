// Package diskusage measures logical file sizes without reading file payloads.
package diskusage

import (
	"context"
	"errors"
	"io"
	"path"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/gamepath"
)

// Directory returns bounded batches. Inspect returns no kind for intentionally
// excluded entries (links, special files and other mounts); a directory with
// nil child is visible but could not be opened. The caller owns each child.
type Directory interface {
	Names(int) ([]string, error)
	Inspect(string) (model.FileEntry, Directory, error)
	Close() error
}

const maxVisited = 4096
const maxNameBytes = 128 << 10
const maxExactSize = 1<<53 - 1 // largest exact integer supported by the web client

type scanner struct {
	ctx                context.Context
	result             model.FileResult
	visited, nameBytes int
	stopped            bool
}
type measurement struct {
	bytes   int64
	partial bool
}

// Scan returns entries relative to the requested folder. Independent name and
// entry budgets keep even JSON-escaped replies within the Spark frame limit.
func Scan(ctx context.Context, q model.FileRequest, root Directory) (model.FileResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	s := scanner{ctx: ctx, result: model.FileResult{ServerID: q.ServerID, Path: q.Path}}
	s.result.Incomplete = s.walk(root, "", model.FolderDepth(q.Path)).partial

	if errors.Is(ctx.Err(), context.Canceled) {
		return model.FileResult{}, ctx.Err()
	}

	return s.result, nil
}

func (s *scanner) walk(dir Directory, prefix string, depth int) measurement {
	var total measurement

	for !s.stopped && s.ctx.Err() == nil {
		names, readErr := dir.Names(64)
		for _, name := range names {
			if s.stopped || s.ctx.Err() != nil || s.visited >= maxVisited {
				s.stopped = true
				total.partial = true

				return total
			}

			s.visited++
			m := s.child(dir, name, path.Join(prefix, name), depth)

			total.partial = total.partial || m.partial
			if m.bytes > maxExactSize-total.bytes {
				total.bytes = maxExactSize
				total.partial = true
			} else {
				total.bytes += m.bytes
			}
		}

		if readErr != nil {
			total.partial = total.partial || !errors.Is(readErr, io.EOF)
			return total
		}
	}

	total.partial = true

	return total
}

func (s *scanner) child(dir Directory, name, rel string, depth int) measurement {
	if !gamepath.Valid(path.Join(s.result.Path, rel), false) {
		return measurement{partial: !gamepath.IsStagingName(name)}
	}

	if s.nameBytes+len(rel) > maxNameBytes {
		s.stopped = true
		return measurement{partial: true}
	}

	entry, child, err := dir.Inspect(name)
	if err != nil {
		return measurement{partial: true}
	}

	if child != nil {
		defer func() { _ = child.Close() }()
	}

	if entry.Kind == "" {
		return measurement{}
	}

	if entry.Kind == model.FileKindDirectory && depth >= model.MaxFolderDepth {
		return measurement{partial: true}
	}

	s.nameBytes += len(rel)
	// Files contribute bytes to their folder, not rows to the measurement result.
	if entry.Kind == model.FileKindFile {
		return measurement{bytes: entry.Size}
	}

	entry.Name = rel
	idx := len(s.result.Entries)

	s.result.Entries = append(s.result.Entries, entry)

	m := measurement{partial: true}
	if child != nil {
		m = s.walk(child, rel, depth+1)
	}

	s.result.Entries[idx].SizePartial = m.partial
	if !m.partial || m.bytes > 0 {
		s.result.Entries[idx].FolderBytes = &m.bytes
	}

	return m
}
