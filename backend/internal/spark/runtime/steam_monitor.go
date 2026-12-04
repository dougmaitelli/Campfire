package runtime

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const steamSweepInterval = time.Minute

type steamTarget struct {
	app       uint32
	seen      time.Time
	available bool
}
type steamRemote struct {
	build uint64
	next  time.Time
}
type steamMonitor struct {
	mu      sync.Mutex
	targets map[string]*steamTarget
	remote  map[uint32]*steamRemote // pointer identity also fences in-flight checks
}

// The existing fleet-wide status collector supplies actual running state even
// when nobody has the dashboard open. Status requests never block on Steam.
func (s *steamMonitor) observe(id string, app uint32, running bool, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !running {
		delete(s.targets, id)
		return false
	}

	if s.targets == nil {
		s.targets = make(map[string]*steamTarget)
	}

	t := s.targets[id]
	if t == nil || t.app != app {
		t = &steamTarget{app: app}
		s.targets[id] = t
	}

	t.seen = now

	return t.available
}

func (s *steamMonitor) invalidate(app uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.remote, app)

	for _, target := range s.targets {
		if target.app == app {
			target.available = false
		}
	}
}

func (m *Manager) watchSteamBuilds() {
	ticker := time.NewTicker(steamSweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.steam.sweep(m.ctx, time.Now, m.publicSteamBuild, m.installedSteamBuild)
		}
	}
}
func (s *steamMonitor) sweep(ctx context.Context, clock func() time.Time, lookup func(context.Context, uint32) (uint64, error), installed func(string, uint32) uint64) {
	type candidate struct {
		id string
		t  *steamTarget
	}

	now := clock()
	groups := map[uint32][]candidate{}

	s.mu.Lock()
	for id, t := range s.targets {
		if now.Sub(t.seen) > 2*steamSweepInterval {
			delete(s.targets, id)
			continue
		}

		groups[t.app] = append(groups[t.app], candidate{id, t})
	}

	if s.remote == nil {
		s.remote = make(map[uint32]*steamRemote)
	}

	for app := range s.remote {
		if len(groups[app]) == 0 {
			delete(s.remote, app)
		}
	}

	s.mu.Unlock()

	for app, servers := range groups {
		if ctx.Err() != nil {
			return
		}

		s.mu.Lock()

		cached := s.remote[app]
		if cached == nil {
			cached = &steamRemote{}
			s.remote[app] = cached
		}
		s.mu.Unlock()

		r := *cached // only the sweep worker writes; invalidation drops the pointer
		if !clock().Before(r.next) {
			build, err := lookup(ctx, app)
			if ctx.Err() != nil {
				return
			}

			completed := clock()
			r = steamRemote{build: build, next: completed.Add(time.Hour)}

			if err != nil {
				slog.Warn("could not check Steam app build", "app_id", app, "error", err)

				r = steamRemote{next: completed.Add(5 * time.Minute)}
			}

			*cached = r
		}

		for _, c := range servers {
			var local uint64
			if r.build != 0 {
				local = installed(c.id, app)
			}

			s.mu.Lock()
			if s.targets[c.id] == c.t && s.remote[app] == cached {
				c.t.available = local != 0 && local != r.build
			}
			s.mu.Unlock()
		}
	}
}
