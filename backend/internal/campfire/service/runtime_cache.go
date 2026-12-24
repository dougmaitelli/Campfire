package service

import (
	"sync"
	"time"

	"campfire/internal/shared/model"
)

// runtimeStatusCache owns placement-fenced snapshots, not the fleet collector.
type runtimeStatusCache struct {
	mu           sync.Mutex
	statuses     map[string]model.RuntimeStatus
	observed     map[string]time.Time
	statusSparks map[string]string
}

func (s *runtimeStatusCache) invalidateStatus(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.dropStatusLocked(id)
}

func (s *runtimeStatusCache) pruneStatuses(targets []model.ResourceTarget) []string {
	present := make(map[string]bool, len(targets))
	for _, target := range targets {
		present[target.ID] = true
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var removed []string

	for id := range s.statuses {
		if !present[id] {
			s.dropStatusLocked(id)
			removed = append(removed, id)
		}
	}

	return removed
}

func (s *runtimeStatusCache) dropStatusLocked(id string) {
	delete(s.statuses, id)
	delete(s.observed, id)
	delete(s.statusSparks, id)
}

// CachedState supplies the latest observed state without blocking collection requests.
func (s *runtimeStatusCache) CachedState(id, sparkID string) model.RuntimeState {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()

	status, observed := s.cachedStatusLocked(id, sparkID, now)
	if !observed.IsZero() && now.Sub(observed) < 10*time.Second {
		return status.State
	}

	return model.RuntimeStateUnknown
}

func (s *runtimeStatusCache) cacheStatus(sparkID string, status model.RuntimeStatus) {
	// Server viewing does not grant console access, and metrics have their own API.
	status = status.ForPanel()
	status.Logs, status.Metrics = "", nil

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.statuses == nil {
		s.statuses = make(map[string]model.RuntimeStatus)
		s.observed = make(map[string]time.Time)
	}

	if s.statusSparks == nil {
		s.statusSparks = make(map[string]string)
	}

	s.statuses[status.ServerID] = status
	s.observed[status.ServerID] = time.Now()
	s.statusSparks[status.ServerID] = sparkID
}

type runtimeStatusObservation struct {
	Status   model.RuntimeStatus
	Observed time.Time
	ValidFor time.Duration
}

// cachedRuntimeStatuses owns synchronization and freshness for cache-only reads.
// Results follow target order; callers never manage the cache mutex.
func (s *runtimeStatusCache) cachedRuntimeStatuses(targets []model.ResourceTarget) []runtimeStatusObservation {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()

	result := make([]runtimeStatusObservation, 0, len(targets))
	for _, target := range targets {
		status, observed := s.cachedStatusLocked(target.ID, target.SparkID, now)

		observation := runtimeStatusObservation{Status: status, Observed: observed}
		if !observed.IsZero() {
			observation.ValidFor = runtimeStatusLifetime - now.Sub(observed)
		}

		result = append(result, observation)
	}

	return result
}

// cachedStatus reads one placed server without allocating a batch.
func (s *runtimeStatusCache) cachedStatus(id, sparkID string) (model.RuntimeStatus, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.cachedStatusLocked(id, sparkID, time.Now())
}

// cachedStatusLocked requires mu. Both private and published reads use the same
// placement fence and observation lifetime, without performing runtime IO.
func (s *runtimeStatusCache) cachedStatusLocked(id, sparkID string, now time.Time) (model.RuntimeStatus, time.Time) {
	status, ok := s.statuses[id]

	observed := s.observed[id]
	if !ok || s.statusSparks[id] != sparkID || observed.IsZero() || now.Sub(observed) >= runtimeStatusLifetime || observed.After(now) {
		return model.RuntimeStatus{ServerID: id, State: model.RuntimeStateUnknown}, time.Time{}
	}

	return status, observed
}
