package runtime

import "time"

type steamMonitor struct {
	updateMonitor[uint32, uint64]
}

func (s *steamMonitor) observe(id string, app uint32, running bool, now time.Time) bool {
	local, remote := s.track(id, app, running, now)
	return local != 0 && remote != 0 && local != remote
}
