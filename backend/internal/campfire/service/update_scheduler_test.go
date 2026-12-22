package service

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

type testUpdateSweep func(context.Context) error

func (f testUpdateSweep) Sweep(ctx context.Context) error { return f(ctx) }

func TestUpdateSchedulerIsolatesFailuresAndJoinsActiveChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()

		var (
			sweeps    []time.Duration
			blocked   int
			completed int
		)

		s := NewUpdateScheduler(testUpdateSweep(func(context.Context) error {
			sweeps = append(sweeps, time.Since(start))
			return errors.New("source unavailable")
		}), testUpdateSweep(func(ctx context.Context) error {
			blocked++

			<-ctx.Done()

			completed++

			return ctx.Err()
		}))
		s.Start(t.Context())
		// One source stays blocked while the other fails and retries twice.
		time.Sleep(21 * time.Minute)
		s.Close()

		if len(sweeps) != 3 || sweeps[0] != 0 || sweeps[1] != 10*time.Minute || sweeps[2] != 20*time.Minute {
			t.Fatal("blocked checker delayed independent sweeps", sweeps)
		}

		if blocked != 1 || completed != 1 {
			t.Fatal("overlapping or unjoined sweep", blocked, completed)
		}
	})
}
