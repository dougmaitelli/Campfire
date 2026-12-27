package service

import (
	"context"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
)

func (s *ActivityService) readSchedules(ctx context.Context, principal Principal, serverID string, read func(*repository.ActivityRepository, ScheduleReadScope) error) error {
	return s.Store.ReadSchedules(ctx, func(grants *repository.AccessRepository, store *repository.ActivityRepository) error {
		access := AccessService{store: grants}

		scope, err := access.ScheduleAccess(ctx, principal, serverID)
		if err != nil {
			return err
		}

		return read(store, scope)
	})
}

// Schedules lists definitions visible to the current credential.
func (s *ActivityService) Schedules(ctx context.Context, principal Principal, serverID string) ([]database.Schedule, error) {
	var items []database.Schedule

	err := s.readSchedules(ctx, principal, serverID, func(store *repository.ActivityRepository, scope ScheduleReadScope) error {
		var err error

		items, err = store.Schedules(ctx, scope.ScheduleAccess, serverID)

		return err
	})

	return items, err
}

// ExecutionHistoryItem adds a caller-specific decision to history, not run receipts.
type ExecutionHistoryItem struct {
	database.ScheduleRun
	CanRetryOperation bool `json:"can_retry_operation"`
}

// ExecutionPage applies the same credential scope before paging retained history.
func (s *ActivityService) ExecutionPage(ctx context.Context, principal Principal, serverID, scheduleID string, request pagination.Request) (pagination.Page[ExecutionHistoryItem], error) {
	var page pagination.Page[ExecutionHistoryItem]

	err := s.readSchedules(ctx, principal, serverID, func(store *repository.ActivityRepository, scope ScheduleReadScope) error {
		rows, err := store.ExecutionPage(ctx, scope.ScheduleAccess, serverID, scheduleID, request)
		if err != nil {
			return err
		}

		page.Pagination = rows.Pagination
		page.Items = make([]ExecutionHistoryItem, len(rows.Items))

		for i, row := range rows.Items {
			grants := scope.serverGrants[row.ServerID]

			if scope.AllServers {
				grants = scope.adminGrants
			}

			page.Items[i] = ExecutionHistoryItem{
				ScheduleRun:       row.ScheduleRun,
				CanRetryOperation: CanRetryOperation(row, grants),
			}
		}

		return nil
	})

	return page, err
}
