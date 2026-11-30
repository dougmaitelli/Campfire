package sftp

import (
	"path"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// Keep only opaque Spark staging handles, never credentials or file contents.
type resumeOwner struct {
	user, version, token int64
	fingerprint          string
}
type resumeKey struct {
	resumeOwner
	server, path string
}
type checkpoint struct {
	upload, revision string
	size             int64
	modified         time.Time
}

func (c checkpoint) valid(now time.Time) bool {
	return c.size > 0 && now.Before(c.modified.Add(time.Hour))
}

type resumeSlot struct {
	checkpoint
	active bool
}
type resumeTable struct {
	mu    sync.Mutex
	slots map[resumeKey]resumeSlot
}

func (h *fileHandler) resumeKey(name string) resumeKey {
	return resumeKey{h.owner, h.id, path.Clean("/" + name)}
}

// Reserve before contacting Spark so a second connection cannot claim, replace,
// or cancel the same handle. No network or filesystem I/O under this lock.
func (t *resumeTable) reserve(k resumeKey) (checkpoint, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := time.Now()
	for key, s := range t.slots {
		if !s.active && !s.valid(now) {
			delete(t.slots, key)
		}
	}

	if t.slots == nil {
		t.slots = make(map[resumeKey]resumeSlot)
	}

	s, ok := t.slots[k]
	if s.active || (!ok && len(t.slots) >= 4096) {
		return checkpoint{}, sftp.ErrSSHFxFailure
	}

	s.active = true
	t.slots[k] = s

	return s.checkpoint, nil
}
func (t *resumeTable) set(k resumeKey, c checkpoint, active bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !active && !c.valid(time.Now()) {
		delete(t.slots, k)
		return
	}

	t.slots[k] = resumeSlot{c, active}
}
