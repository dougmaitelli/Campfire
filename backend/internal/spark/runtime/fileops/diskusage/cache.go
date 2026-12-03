package diskusage

import (
	"context"
	"strings"
	"sync"
	"time"

	"campfire/internal/shared/model"
)

// Cache retains at most sixteen bounded scans across all servers. Only folder
// rows survive a scan; regular file metadata always comes from the listing.
type Cache struct {
	mu        sync.Mutex
	snapshots []snapshot
	pending   map[scope]*flight
}
type scope struct{ server, path string }
type snapshot struct {
	scope
	at      time.Time
	stale   bool
	partial bool
	dirs    map[string][]model.FileEntry
}
type flight struct {
	done    chan struct{}
	invalid bool
	result  model.FileResult
	err     error
}

const freshness = time.Minute
const capacity = 16

func contains(parent, child string) bool {
	return parent == "." || parent == child || strings.HasPrefix(child, parent+"/")
}
func (k scope) intersects(other scope) bool {
	return k.server == other.server && (contains(k.path, other.path) || contains(other.path, k.path))
}

func makeSnapshot(k scope, r model.FileResult) snapshot {
	s := snapshot{scope: k, at: time.Now(), partial: r.Incomplete, dirs: map[string][]model.FileEntry{k.path: nil}}
	for _, e := range r.Entries {
		if e.Kind != model.FileKindDirectory {
			continue
		}

		parent := k.path

		rel := e.Name
		if i := strings.LastIndexByte(rel, '/'); i >= 0 {
			parent = absolute(k.path, rel[:i])
			e.Name = rel[i+1:]
		}

		s.dirs[parent] = append(s.dirs[parent], e)

		full := absolute(k.path, rel)
		if _, ok := s.dirs[full]; !ok {
			s.dirs[full] = nil
		}
	}

	return s
}
func absolute(root, rel string) string {
	if root == "." {
		return rel
	}

	return root + "/" + rel
}

// Look up the most recent covering snapshot. A partial ancestor cannot prove
// coverage for a descendant; drill-down gets its own bounded scan instead.
func (c *Cache) lookup(k scope, fresh bool) (model.FileResult, bool) {
	for i := len(c.snapshots) - 1; i >= 0; i-- {
		s := &c.snapshots[i]
		if s.server != k.server {
			continue
		}

		rows, ok := s.dirs[k.path]
		if !ok || s.partial && s.path != k.path {
			continue
		}

		if fresh && (s.stale || time.Since(s.at) >= freshness) {
			break
		}

		return model.FileResult{ServerID: k.server, Path: k.path, Incomplete: s.partial, Entries: rows, RefreshAfterMS: max(1, (freshness - time.Since(s.at)).Milliseconds())}, true
	}

	return model.FileResult{}, false
}

// Measure is called on demand, outside the listing path. Concurrent requests
// for the same scope share one walk. A mutation during a walk prevents that
// result from entering the cache as fresh.
func (c *Cache) Measure(ctx context.Context, q model.FileRequest, scan func() (model.FileResult, error)) (model.FileResult, error) {
	k := scope{q.ServerID, q.Path}

	c.mu.Lock()
	if r, ok := c.lookup(k, true); ok {
		c.mu.Unlock()
		return r, nil
	}

	if f := c.pending[k]; f != nil {
		c.mu.Unlock()

		select {
		case <-ctx.Done():
			return model.FileResult{}, ctx.Err()
		case <-f.done:
			return f.result, f.err
		}
	}

	if c.pending == nil {
		c.pending = make(map[scope]*flight)
	}

	f := &flight{done: make(chan struct{})}
	c.pending[k] = f
	c.mu.Unlock()

	r, err := scan()

	var s snapshot
	if err == nil {
		s = makeSnapshot(k, r)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if err == nil {
		s.stale = f.invalid

		for i, old := range c.snapshots {
			if old.scope == k {
				c.snapshots = append(c.snapshots[:i], c.snapshots[i+1:]...)
				break
			}
		}

		if len(c.snapshots) == capacity {
			c.snapshots = c.snapshots[1:]
		}

		c.snapshots = append(c.snapshots, s)
		r.Entries = s.dirs[k.path]

		r.RefreshAfterMS = freshness.Milliseconds()
		if f.invalid {
			r.RefreshAfterMS = 1000
		}
	}

	f.result, f.err = r, err

	delete(c.pending, k)
	close(f.done)

	return r, err
}

// Decorate never schedules work or waits for a scan. Return the last known
// measurements, even if stale, while the browser requests fresh ones.
func (c *Cache) Decorate(r *model.FileResult) {
	c.mu.Lock()
	cached, ok := c.lookup(scope{r.ServerID, r.Path}, false)
	c.mu.Unlock()

	if !ok {
		return
	}

	byName := make(map[string]model.FileEntry, len(cached.Entries))
	for _, e := range cached.Entries {
		byName[e.Name] = e
	}

	for i, e := range r.Entries {
		if e.Kind == model.FileKindDirectory {
			m := byName[e.Name]
			r.Entries[i].FolderBytes = m.FolderBytes
			r.Entries[i].SizePartial = m.SizePartial
		}
	}
}

// Invalidate marks overlapping snapshots stale, including scans still in flight.
func (c *Cache) Invalidate(server, path string) {
	if path == "" {
		return
	}

	k := scope{server, path}

	c.mu.Lock()
	defer c.mu.Unlock()

	for i := range c.snapshots {
		if c.snapshots[i].intersects(k) {
			c.snapshots[i].stale = true
		}
	}

	for key, f := range c.pending {
		if key.intersects(k) {
			f.invalid = true
		}
	}
}

// After attaches cached totals to browser listings or marks affected scans stale
// after a mutation. Even an unsuccessful batch can have changed some entries.
func (c *Cache) After(q model.FileRequest, r *model.FileResult, err error) {
	switch q.Operation {
	case model.FileOperationList:
		if err == nil && q.Browse != nil {
			c.Decorate(r)
		}
	case model.FileOperationWrite, model.FileOperationDelete, model.FileOperationMkdir, model.FileOperationChmod, model.FileOperationUploadCommit:
		c.Invalidate(q.ServerID, q.Path)
	case model.FileOperationCopy:
		c.Invalidate(q.ServerID, q.Destination)
	case model.FileOperationRename:
		c.Invalidate(q.ServerID, q.Path)
		c.Invalidate(q.ServerID, q.Destination)
	}
}
