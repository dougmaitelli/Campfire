package service

import (
	"context"
	"crypto/rand"
	"slices"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

// attempt records and dispatches an explicitly requested retry.
func (s *ActivityService) attempt(ctx context.Context, principal Principal, old database.ScheduleRun) (database.ScheduleRun, error) {
	server, err := s.lifecycle.Servers.Get(ctx, old.ServerID)
	if err != nil {
		return database.ScheduleRun{}, err
	}

	now := time.Now().Unix()

	run := database.ScheduleRun{ID: rand.Text(), ScheduleID: old.ScheduleID, RetryOf: old.ID, ServerID: server.ID, ServerName: server.Name, Action: old.Action, UserID: principal.UserID, Username: principal.Username, State: execution.Dispatching, CreatedAt: now, StartedAt: now}

	run.AuthorizationScopes = principal.TokenScopes
	run.OnlyWhenRunning = old.OnlyWhenRunning

	if old.Action == model.ServerActionBackup {
		run.BackupMode = old.BackupMode.Normalized()

		run.BackupStopServer = old.BackupStopServer
	}

	if old.ScheduleID != "" {
		run.AuthorizationPermission = accessperm.ServerSchedulesRun
	}

	if err := s.Store.CreateRun(ctx, &run); err != nil {
		return database.ScheduleRun{}, err
	}

	if err := s.process(ctx, run); err != nil {
		return database.ScheduleRun{}, err
	}

	return s.Store.Run(ctx, run.ID)
}

// Retry creates a new tracked execution and never silently replays uncertain node work.
func (s *ActivityService) Retry(ctx context.Context, principal Principal, id string) (database.ScheduleRun, error) {
	old, err := s.Store.Run(ctx, id)
	if err != nil {
		return database.ScheduleRun{}, err
	}

	if old.Action == database.ScheduleActionPlugin {
		if !principal.CanManagePlugins() {
			return database.ScheduleRun{}, repository.ErrAccessDenied
		}

		return database.ScheduleRun{}, repository.ErrAccessInput
	}

	for _, required := range retryPermissions(old) {
		if err := s.authorize(ctx, principal, old.ServerID, required); err != nil {
			return database.ScheduleRun{}, err
		}
	}

	if !RetryableExecution(old) {
		return database.ScheduleRun{}, repository.ErrAccessInput
	}

	return s.attempt(ctx, principal, old)
}

func retryPermissions(run database.ScheduleRun) []model.PermissionID {
	action := accessperm.Action(run.Action)

	if run.ScheduleID != "" {
		return []model.PermissionID{action, accessperm.ServerSchedulesRun}
	}

	return []model.PermissionID{action}
}

// CanRetryOperation projects retry eligibility using effective server grants.
func CanRetryOperation(row repository.ExecutionRow, grants []model.PermissionID) bool {
	if !row.ServerExists || !RetryableExecution(row.ScheduleRun) {
		return false
	}

	for _, required := range retryPermissions(row.ScheduleRun) {
		if !slices.Contains(grants, required) {
			return false
		}
	}

	return true
}

// RetryableExecution shares lifecycle eligibility with history controls. Current
// actor and source permissions are still checked on every retry request.
func RetryableExecution(run database.ScheduleRun) bool {
	return run.PluginID == "" && slices.Contains([]execution.State{execution.Failed, execution.Interrupted}, run.State) && slices.Contains([]model.ServerAction{model.ServerActionInstall, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionBackup}, run.Action)
}
