package service

import (
	"context"
	"errors"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

var errSparkDisabled = errors.New("spark is disabled before dispatch")
var errServerNotRunning = errors.New("schedule requires a running server")

func (s *ActivityService) finish(ctx context.Context, run database.ScheduleRun, state execution.State, message string) error {
	return s.Store.FinishRun(ctx, run, state, message, time.Now())
}

func (s *ActivityService) checkExecution(ctx context.Context, run database.ScheduleRun) (Principal, error) {
	principal, err := s.principal(ctx, run.UserID)

	principal.ScopeLimit = run.AuthorizationScopes
	if err == nil {
		err = s.authorize(ctx, principal, run.ServerID, accessperm.Action(run.Action))
		if err == nil && run.ScheduleID != "" {
			required := run.AuthorizationPermission
			if required == "" {
				required = accessperm.ServerSchedulesManage
			}

			err = s.authorize(ctx, principal, run.ServerID, required)
		}
	}

	if err != nil {
		return principal, err
	}

	if run.PluginID != "" {
		if err := s.Store.CheckPluginOperation(ctx, run); err != nil {
			return principal, err
		}
	}

	server, err := s.lifecycle.Servers.Get(ctx, run.ServerID)
	if err != nil {
		return principal, err
	}

	if run.Action == model.ServerActionCommand && !server.ConsoleCommands {
		return principal, errConsoleCommandsUnsupported
	}

	node, err := s.lifecycle.Sparks.Get(ctx, server.SparkID)
	if err != nil {
		return principal, err
	}

	if node.Disabled {
		return principal, errSparkDisabled
	}

	if s.lifecycle.Sparks.connectivity != nil && !node.Connected {
		return principal, agents.ErrDisconnectedBeforeSend
	}

	return principal, err
}

// rejectAttempt records definite rejections. Unknown errors remain unhandled so
// callers can preserve the distinction between preflight and uncertain dispatch.
func (s *ActivityService) rejectAttempt(ctx context.Context, run database.ScheduleRun, err error) (bool, error) {
	state := execution.Failed

	var message string

	switch {
	case errors.Is(err, errConsoleCommandsUnsupported):
		message = "This game does not support console commands."
	case errors.Is(err, errServerNotRunning):
		state = execution.Skipped
		message = "This schedule only runs when the game is running and ready."
	case errors.Is(err, errServerNotReady):
		message = errServerNotReady.Error()
	case errors.Is(err, agents.ErrDisconnectedBeforeSend):
		message = "Spark became unavailable before dispatch."
	case errors.Is(err, errSparkDisabled):
		message = "Hosting Spark is disabled; execution was skipped."
	case errors.Is(err, repository.ErrJobActive):
		message = "Server is reserved by a transfer or copy; this execution was skipped."
	case errors.Is(err, repository.ErrServerDeleting):
		message = "Server deletion is pending; this execution was skipped."
	case errors.Is(err, repository.ErrPluginOperationExpired):
		message = "Plugin operation expired before dispatch."
	case errors.Is(err, ErrServerActive):
		message = "Server already has an active operation; this execution was skipped."
	case errors.Is(err, repository.ErrAccessDenied), errors.Is(err, repository.ErrAccessNotFound), errors.Is(err, ErrServerNotFound):
		message = "Execution permission was revoked or the server was removed."
	default:
		return false, nil
	}

	return true, s.finish(ctx, run, state, message)
}

func (s *ActivityService) process(ctx context.Context, run database.ScheduleRun) (err error) {
	if run.State != execution.Dispatching && run.State != execution.Queued {
		return s.pollExecution(ctx, run)
	}

	queued := run.State == execution.Queued

	principal, preflight := s.checkExecution(ctx, run)
	if queued {
		// Sparks reconnect after worker startup. Rotate offline work without
		// claiming it; checkExecution checks approval and expiry first.
		if errors.Is(preflight, agents.ErrDisconnectedBeforeSend) {
			return s.Store.TouchRun(ctx, run.ID)
		}

		// Reject expired or revoked operations even when all dispatchers
		// are busy. Leave ready work unclaimed until a slot is free.
		if preflight == nil && !s.promote(run.ServerID) {
			return s.Store.TouchRun(ctx, run.ID)
		}

		claimed, err := s.Store.ClaimPluginOperation(ctx, &run)
		if err != nil || !claimed {
			return err
		}
	}

	defer func() {
		if err == nil {
			return
		}

		// A claimed execution must not remain dispatching when its request
		// disconnects. Never replay a command whose acknowledgement was lost.
		record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()

		err = errors.Join(err, s.finish(record, run, execution.Interrupted, "Dispatch could not be confirmed; verify server state before retrying."))
	}()

	if err := s.Store.TouchRun(ctx, run.ID); err != nil {
		return err
	}

	if preflight != nil {
		if handled, rejectionErr := s.rejectAttempt(ctx, run, preflight); handled {
			return rejectionErr
		}

		return preflight
	}

	status, err := s.lifecycle.executeTracked(WithActor(ctx, principal), run)
	if err != nil {
		if queued && errors.Is(err, agents.ErrDisconnectedBeforeSend) {
			return s.Store.RequeuePluginOperation(ctx, run.ID)
		}

		if handled, rejectionErr := s.rejectAttempt(ctx, run, err); handled {
			return rejectionErr
		}

		return s.finish(ctx, run, execution.Interrupted, "Dispatch failed; verify server state before retrying.")
	}

	if status.Busy && run.Action != model.ServerActionCommand {
		if err := s.Store.UpdateRun(ctx, run.ID, execution.Running, "", time.Now()); err != nil {
			return err
		}
	}

	return s.observe(ctx, run, status)
}

func (s *ActivityService) pollExecution(ctx context.Context, run database.ScheduleRun) error {
	if err := s.Store.TouchRun(ctx, run.ID); err != nil {
		return err
	}

	status, err := s.lifecycle.Action(ctx, run.ServerID, model.ServerActionStatus)
	if err != nil {
		if time.Since(time.Unix(run.StartedAt, 0)) > 46*time.Minute {
			return s.finish(ctx, run, execution.Interrupted, "Could not confirm the result; verify server state before retrying.")
		}

		return nil
	}

	return s.observe(ctx, run, status)
}

func (s *ActivityService) observe(ctx context.Context, run database.ScheduleRun, status model.RuntimeStatus) error {
	if run.Action == model.ServerActionCommand {
		return s.finish(ctx, run, execution.Succeeded, "")
	}

	if status.OperationID != run.ID {
		return s.finish(ctx, run, execution.Interrupted, "The node reports a different operation; verify server state before retrying.")
	}

	if run.Action == model.ServerActionUpdateRuntime {
		if status.Busy {
			return nil
		}

		// Persist only known result keys, never registry output or Docker errors.
		switch status.RuntimeUpdateResult {
		case model.RuntimeUpdateRolledBack, model.RuntimeUpdateRollbackFailed:
			return s.finish(ctx, run, execution.Failed, "lifecycle.runtime."+string(status.RuntimeUpdateResult))
		}

		if status.OperationState == model.OperationInterrupted || status.ErrorCode == model.RuntimeOperationInterrupted {
			return s.finish(ctx, run, execution.Interrupted, "lifecycle.runtime.unconfirmed")
		}

		if status.Error != "" || status.ErrorCode != "" || status.OperationState == model.OperationFailed {
			return s.finish(ctx, run, execution.Failed, "lifecycle.runtime.failed")
		}

		switch status.RuntimeUpdateResult {
		case model.RuntimeUpdateUnchanged, model.RuntimeUpdateUpdated:
			return s.finish(ctx, run, execution.Succeeded, "lifecycle.runtime."+string(status.RuntimeUpdateResult))
		default:
			return s.finish(ctx, run, execution.Interrupted, "lifecycle.runtime.unconfirmed")
		}
	}

	if !status.Busy && status.ErrorCode == model.RuntimeOperationInterrupted {
		return s.finish(ctx, run, execution.Interrupted, "Node operation was interrupted.")
	}

	if status.Error != "" {
		return s.finish(ctx, run, execution.Failed, "Node operation failed; inspect server status and logs.")
	}

	if !status.Busy {
		return s.finish(ctx, run, execution.Succeeded, "")
	}

	return nil
}
