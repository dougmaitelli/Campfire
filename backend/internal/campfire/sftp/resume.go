package sftp

import (
	"path"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// This virtual subtree is inside Spark's already-reserved upload namespace.
// Only STAT and non-truncating write opens are supported on its aliases.
const resumePrefix = "/.campfire-upload-resume/"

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
	expires          time.Time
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
		if !s.active && !now.Before(s.expires) {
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

	if !active && (c.size == 0 || !time.Now().Before(c.expires)) {
		delete(t.slots, k)
		return
	}

	t.slots[k] = resumeSlot{c, active}
}
func (t *resumeTable) peek(k resumeKey) (checkpoint, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	s := t.slots[k]

	return s.checkpoint, s.size > 0 && time.Now().Before(s.expires)
}
