package service

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"campfire/internal/shared/limits"
)

// UpdateChecker refreshes due items, leaving manual checks to the service.
type UpdateChecker interface {
	Sweep(context.Context) error
}

// UpdateScheduler shares one ticker but never waits for an unrelated checker.
type UpdateScheduler struct {
	checks []UpdateChecker
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewUpdateScheduler registers independent update checkers.
func NewUpdateScheduler(checks ...UpdateChecker) *UpdateScheduler {
	return &UpdateScheduler{checks: checks}
}

func updateDue(now time.Time, checkedAt int64) bool {
	return checkedAt == 0 || now.Sub(time.Unix(checkedAt, 0)) >= limits.Day
}

// Start runs the first sweep immediately and repeats every ten minutes.
func (s *UpdateScheduler) Start(ctx context.Context) {
	ctx, s.cancel = context.WithCancel(ctx)
	s.wg.Go(func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()

		// Skip ticks for a busy checker instead of queuing catch-up work.
		active := make([]sync.Mutex, len(s.checks))
		for {
			for i, check := range s.checks {
				if ctx.Err() != nil {
					return
				}

				if !active[i].TryLock() {
					continue
				}

				s.wg.Go(func() {
					defer active[i].Unlock()

					if err := check.Sweep(ctx); err != nil && ctx.Err() == nil {
						slog.Error("check for updates", "error", err)
					}
				})
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

// Close cancels pending downloads and waits for the current sweep to stop.
func (s *UpdateScheduler) Close() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}
