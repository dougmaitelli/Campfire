package runtime

import "time"

// Release idle uploads even if this server never receives another request.
func (m *Manager) watchIdleUploads() {
	ticks := time.NewTicker(time.Minute)
	defer ticks.Stop()

	for {
		select {
		case <-m.ctx.Done():
			return
		case now := <-ticks.C:
			m.expireIdleUploads(now)
		}
	}
}

func (m *Manager) expireIdleUploads(now time.Time) {
	m.mu.Lock()

	entries := make([]*entry, 0, len(m.entries))
	for _, e := range m.entries {
		entries = append(entries, e)
	}
	m.mu.Unlock()

	for _, e := range entries {
		if e.mu.TryLock() {
			e.expireUploads(now)
			e.mu.Unlock()
		}
	}
}

func (e *entry) expireUploads(now time.Time) {
	e.files.ExpireUploads(now)
	e.expireBackupUploads(now)
}
