package service

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"campfire/internal/shared/limits"
)

const updateSweepInterval = 10 * time.Minute

// UpdateChecker refreshes due items, leaving manual checks to the service.
type UpdateChecker interface {
	Sweep(context.Context) error
}

// UpdateScheduler runs each checker independently without overlapping its sweeps.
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

// Start runs the first sweep immediately and waits ten minutes after each sweep.
func (s *UpdateScheduler) Start(ctx context.Context) {
	ctx, s.cancel = context.WithCancel(ctx)

	for _, check := range s.checks {
		s.wg.Go(func() {
			timer := time.NewTimer(0)
			defer timer.Stop()

			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}

				if ctx.Err() != nil {
					return
				}

				if err := check.Sweep(ctx); err != nil && ctx.Err() == nil {
					slog.Error("check for updates", "error", err)
				}

				// A fixed ticker could fire before a slow fetch is due for retry.
				timer.Reset(updateSweepInterval)
			}
		})
	}
}

// Close cancels pending downloads and waits for the current sweep to stop.
func (s *UpdateScheduler) Close() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}
