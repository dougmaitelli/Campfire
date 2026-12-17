package runtime

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	updateSweepInterval = time.Minute
	// Each source has its own budget. A Steam check runs a 512 MiB container.
	updateWorkers = 2
)

type updateTarget[K comparable, V any] struct {
	key       K
	seen      time.Time
	installed V
}

type remoteVersion[V any] struct {
	value V
	next  time.Time
}

// One cache per source on each Spark. A new pointer fences any lookup that
// started before an explicit update, even when the tag/app stays the same.
type updateMonitor[K comparable, V comparable] struct {
	sweeping sync.Mutex
	mu       sync.Mutex
	targets  map[string]*updateTarget[K, V]
	remote   map[K]*remoteVersion[V]
}

// The fleet status collector supplies the active set. Reading a status never
// waits for Steam, the registry or a local manifest scan.
func (s *updateMonitor[K, V]) track(id string, key K, active bool, now time.Time) (installed, remote V) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !active {
		delete(s.targets, id)
		return
	}

	if s.targets == nil {
		s.targets = make(map[string]*updateTarget[K, V])
	}

	t := s.targets[id]
	if t == nil || t.key != key {
		t = &updateTarget[K, V]{key: key}
		s.targets[id] = t
	}

	t.seen = now
	if r := s.remote[key]; r != nil {
		return t.installed, r.value
	}

	return
}

func (s *updateMonitor[K, V]) invalidate(key K) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.remote, key)

	var zero V

	for _, t := range s.targets {
		if t.key == key {
			t.installed = zero
		}
	}
}

// A successful explicit pull is already a fresh registry observation.
func (s *updateMonitor[K, V]) publish(key K, value V, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.remote == nil {
		s.remote = make(map[K]*remoteVersion[V])
	}

	s.remote[key] = &remoteVersion[V]{value: value, next: now.Add(time.Hour)}
}

func (m *Manager) watchUpdates() {
	ticker := time.NewTicker(updateSweepInterval)
	defer ticker.Stop()

	var sweeps sync.WaitGroup
	defer sweeps.Wait()

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			sweeps.Go(func() { m.steam.sweep(m.ctx, time.Now, m.publicSteamBuild, m.installedSteamBuild) })
			sweeps.Go(func() { m.images.sweep(m.ctx, time.Now, m.registryImage, m.installedRuntimeImage) })
		}
	}
}

// Skip ticks for a busy source rather than queuing snapshots of the fleet.
// Neither remote lookups nor local reads hold the status cache lock.
func (s *updateMonitor[K, V]) sweep(ctx context.Context, clock func() time.Time, lookup func(context.Context, K) (V, error), installed func(string, K) V) {
	if ctx.Err() != nil || !s.sweeping.TryLock() {
		return
	}
	defer s.sweeping.Unlock()

	type candidate struct {
		id string
		t  *updateTarget[K, V]
	}

	now := clock()
	groups := make(map[K][]candidate)

	s.mu.Lock()
	for id, t := range s.targets {
		if now.Sub(t.seen) > 2*updateSweepInterval {
			delete(s.targets, id)
			continue
		}

		if installed != nil {
			groups[t.key] = append(groups[t.key], candidate{id, t})
		} else {
			groups[t.key] = nil
		}
	}

	if s.remote == nil {
		s.remote = make(map[K]*remoteVersion[V])
	}

	for key := range s.remote {
		if _, ok := groups[key]; !ok {
			delete(s.remote, key)
		}
	}
	s.mu.Unlock()

	if len(groups) == 0 {
		return
	}

	var zero V

	refresh := func(key K) {
		s.mu.Lock()

		cached := s.remote[key]
		if cached == nil {
			cached = &remoteVersion[V]{}
			s.remote[key] = cached
		}
		s.mu.Unlock()

		if !clock().Before(cached.next) {
			value, err := lookup(ctx, key)
			if ctx.Err() != nil {
				return
			}

			completed := clock()
			next := completed.Add(time.Hour)

			if err != nil {
				slog.Warn("Could not check for updates", "target", key, "error", err)

				value, next = zero, completed.Add(5*time.Minute)
			}

			s.mu.Lock()
			if s.remote[key] != cached {
				s.mu.Unlock()
				return
			}

			*cached = remoteVersion[V]{value: value, next: next}
			s.mu.Unlock()
		}

		if cached.value == zero {
			return
		}

		for _, c := range groups[key] {
			if ctx.Err() != nil {
				return
			}

			s.mu.Lock()
			current := s.targets[c.id] == c.t && s.remote[key] == cached
			s.mu.Unlock()

			if !current {
				continue
			}

			local := installed(c.id, key)

			s.mu.Lock()
			if ctx.Err() == nil && s.targets[c.id] == c.t && s.remote[key] == cached {
				c.t.installed = local
			}
			s.mu.Unlock()
		}
	}

	jobs := make(chan K)

	var workers sync.WaitGroup
	defer workers.Wait()
	defer close(jobs)

	for range min(updateWorkers, len(groups)) {
		workers.Go(func() {
			for key := range jobs {
				if ctx.Err() != nil {
					return
				}

				refresh(key)
			}
		})
	}

	for key := range groups {
		select {
		case <-ctx.Done():
			return
		case jobs <- key:
		}
	}
}
