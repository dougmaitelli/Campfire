package service

import (
	"context"
	"log/slog"
	"sync"
	"time"

	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

const runtimeStatusInterval = 3 * time.Second
const runtimeStatusLifetime = 15 * time.Second

// RuntimeStatusService collects once per fleet, independently of browser count.
type RuntimeStatusService struct {
	lifecycle      *ServerLifecycleService
	collectMu      sync.Mutex
	lastCrashPrune time.Time
	availability   map[string]availabilityObservation
	cancel         context.CancelFunc
	wg             sync.WaitGroup
}

// NewRuntimeStatusService constructs the shared lifecycle status collector.
func NewRuntimeStatusService(lifecycle *ServerLifecycleService) *RuntimeStatusService {
	return &RuntimeStatusService{lifecycle: lifecycle}
}

// Start begins bounded background collection, including an immediate sample.
func (s *RuntimeStatusService) Start(ctx context.Context) {
	ctx, s.cancel = context.WithCancel(ctx)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()

		ticker := time.NewTicker(runtimeStatusInterval)
		defer ticker.Stop()

		for {
			if err := s.Collect(ctx); err != nil && ctx.Err() == nil {
				slog.Error("collect runtime status", "error", err)
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Close cancels collection and waits for active inspections to exit.
func (s *RuntimeStatusService) Close() {
	if s.cancel != nil {
		s.cancel()
	}

	s.wg.Wait()
}

// Collect refreshes runtime status with one bounded worker pool for the fleet.
func (s *RuntimeStatusService) Collect(ctx context.Context) error {
	s.collectMu.Lock()
	defer s.collectMu.Unlock()

	d := s.lifecycle
	if d.Crashes != nil && time.Since(s.lastCrashPrune) >= time.Hour {
		if err := d.Crashes.Prune(ctx); err != nil {
			return err
		}

		s.lastCrashPrune = time.Now()
	}

	targets, err := d.History.Store.Targets(ctx, 0, true)
	if err != nil {
		return err
	}

	nodes, err := d.Sparks.List(ctx)
	if err != nil {
		return err
	}

	online := make(map[string]model.Spark, len(nodes))
	for _, node := range nodes {
		if node.Connected && !node.Disabled {
			online[node.ID] = node
		}
	}

	for _, id := range d.pruneStatuses(targets) {
		d.forgetDelivery(id)
	}

	jobs := make(chan model.ResourceTarget)

	var workers sync.WaitGroup
	for range min(resourceSamplingConcurrency, len(targets)) {
		workers.Add(1)
		go func() {
			defer workers.Done()

			for target := range jobs {
				node, connected := online[target.SparkID]
				if !connected {
					d.cacheStatus(target.SparkID, model.RuntimeStatus{ServerID: target.ID, State: model.RuntimeStateUnknown})
					continue
				}

				sample, cancel := context.WithTimeout(ctx, resourceSampleTimeout)
				if !configureUpgradeRequired(node) {
					if err := d.syncChanged(sample, target.ID); err != nil && sample.Err() == nil {
						slog.Warn("deliver saved server configuration", "server", target.ID, "error", err)
					}
				}

				_, err := d.Action(sample, target.ID, model.ServerActionStatus)

				cancel()

				if err != nil && ctx.Err() == nil {
					d.cacheStatus(target.SparkID, model.RuntimeStatus{ServerID: target.ID, State: model.RuntimeStateUnknown})
				}
			}
		}()
	}

	for _, target := range targets {
		select {
		case jobs <- target:
		case <-ctx.Done():
			close(jobs)
			workers.Wait()

			return ctx.Err()
		}
	}

	close(jobs)
	workers.Wait()

	observations := d.cachedRuntimeStatuses(targets)

	return s.recordAvailability(ctx, targets, observations, time.Now())
}

// RuntimeStatuses authorizes every read; it never contacts Spark or Docker.
func (s *RuntimeObserver) RuntimeStatuses(ctx context.Context, principal Principal) ([]model.RuntimeStatus, error) {
	result := []model.RuntimeStatus{}
	if !principal.tokenAllows(accessperm.ServerView) {
		return result, nil
	}

	if s.History == nil {
		return nil, ErrDeploymentUnavailable
	}

	targets, err := s.History.Store.Targets(ctx, principal.UserID, principal.Admin)
	if err != nil {
		return nil, err
	}

	for _, observation := range s.cachedRuntimeStatuses(targets) {
		result = append(result, observation.Status)
	}

	return result, nil
}
