package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
)

const activityWorkers = 4

func (s *ActivityService) pollActivity(ctx context.Context) {
	defer s.wg.Done()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	var after *database.Schedule

	for {
		runs, err := s.Store.Pending(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("read active executions", "error", err)
		}

		for _, run := range runs {
			s.dispatchPending(ctx, run)
		}

		schedules, err := s.Store.DueAfter(ctx, time.Now(), after)
		if err != nil && ctx.Err() == nil {
			slog.Error("read due schedules", "error", err)
		}

		// Advance even when this page is unavailable or busy. Wrap after the
		// final page so skipped occurrences are retried without changing them.
		if err == nil {
			after = nil
			if len(schedules) > 0 {
				after = &schedules[len(schedules)-1]
			}
		}

		for _, item := range schedules {
			s.dispatchDue(ctx, item)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *ActivityService) dispatchPending(ctx context.Context, run database.ScheduleRun) {
	if s.reserve(run.ServerID, run.State == execution.Queued) {
		s.run(ctx, run)
	}
}

func (s *ActivityService) dispatchDue(ctx context.Context, item database.Schedule) {
	// Plugin claims enqueue work transactionally. They neither need a Spark
	// nor occupy a dispatch slot while the panel worker owns the attempt.
	plugin := item.Action == database.ScheduleActionPlugin
	if !plugin && (!s.available(ctx, item.ServerID) || !s.reserve(item.ServerID, false)) {
		return
	}

	run, err := s.Store.ClaimSchedule(ctx, item.ID, time.Now(), nil)
	if err != nil {
		if !plugin {
			s.release(item.ServerID)
		}

		if !errors.Is(err, repository.ErrAccessConflict) && !errors.Is(err, repository.ErrAccessNotFound) && ctx.Err() == nil {
			slog.Error("claim scheduled execution", "error", err)
		}

		return
	}

	if !plugin {
		s.run(ctx, run)
	}
}

// available leaves definitions pending while the assigned Spark cannot accept work.
func (s *ActivityService) available(ctx context.Context, serverID string) bool {
	server, err := s.lifecycle.Servers.Get(ctx, serverID)
	if err != nil {
		return false
	}

	node, err := s.lifecycle.Sparks.Get(ctx, server.SparkID)

	return err == nil && !node.Disabled && (s.lifecycle.Sparks.connectivity == nil || node.Connected)
}

// Queued plugin work checks authorization, expiry and connectivity in a
// separate bounded pool. Both pools exclude other work on the same server.
func (s *ActivityService) reserve(serverID string, queued bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.active[serverID] || s.checking[serverID] {
		return false
	}

	pool := s.active
	if queued {
		pool = s.checking
	}

	if len(pool) >= activityWorkers {
		return false
	}

	pool[serverID] = true

	return true
}

func (s *ActivityService) promote(serverID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.active) >= activityWorkers {
		return false
	}

	delete(s.checking, serverID)
	s.active[serverID] = true

	return true
}

func (s *ActivityService) release(serverID string) {
	s.mu.Lock()
	delete(s.active, serverID)
	delete(s.checking, serverID)
	s.mu.Unlock()
}

func (s *ActivityService) run(ctx context.Context, run database.ScheduleRun) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.release(run.ServerID)

		if err := s.process(ctx, run); err != nil && ctx.Err() == nil {
			slog.Error("process execution", "run", run.ID, "error", err)
		}
	}()
}
