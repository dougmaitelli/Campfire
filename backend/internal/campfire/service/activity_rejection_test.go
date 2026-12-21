package service

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/shared/model"
)

func TestExecutionRejectionsAreClassifiedInOnePlace(t *testing.T) {
	for _, test := range []struct {
		name    string
		err     error
		state   execution.State
		message string
	}{
		{"unsupported commands", errConsoleCommandsUnsupported, execution.Failed, "This game does not support console commands."},
		{"not running", errServerNotRunning, execution.Skipped, "This schedule only runs when the game is running and ready."},
		{"offline", agents.ErrDisconnectedBeforeSend, execution.Failed, "Spark became unavailable before dispatch."},
		{"disabled", errSparkDisabled, execution.Failed, "Hosting Spark is disabled; execution was skipped."},
		{"busy", ErrServerActive, execution.Failed, "Server already has an active operation; this execution was skipped."},
		{"access denied", repository.ErrAccessDenied, execution.Failed, "Execution permission was revoked or the server was removed."},
		{"access missing", repository.ErrAccessNotFound, execution.Failed, "Execution permission was revoked or the server was removed."},
		{"server missing", ErrServerNotFound, execution.Failed, "Execution permission was revoked or the server was removed."},
		{"unknown", errors.New("connection lost"), "", ""},
		{"no error", nil, "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _, _, owner := activityFixture(t)
			item := savedSchedule(t, s, owner, model.ServerActionCommand)

			run, err := s.Store.ClaimSchedule(t.Context(), item.ID, time.Now(), nil)
			if err != nil {
				t.Fatal(err)
			}

			cause := test.err
			if cause != nil {
				cause = fmt.Errorf("wrapped: %w", cause)
			}

			handled, err := s.rejectAttempt(t.Context(), run, cause)
			if err != nil || handled != (test.state != "") {
				t.Fatal("incorrect rejection handling", handled, err)
			}

			final, err := s.Store.Run(t.Context(), run.ID)
			if err != nil {
				t.Fatal(err)
			}

			if !handled {
				if final.State != execution.Dispatching || final.Message != "" {
					t.Fatal("unknown error modified execution", final)
				}
			} else if final.State != test.state || final.Message != test.message {
				t.Fatal("incorrect rejection result", final)
			}
		})
	}
}

func TestTrackedOperationsRespectJobReservations(t *testing.T) {
	for _, kind := range []model.JobType{model.JobTransfer, model.JobCopy} {
		t.Run(string(kind), func(t *testing.T) {
			s, db, runtime, item, admin := pluginOperationFixture(t, model.ServerActionStart)
			ctx := t.Context()
			run := invokePluginOperation(t, s, admin, item)

			job := database.ServerJob{
				ID: "reserved", Type: kind, Status: model.JobPending, Step: model.JobPreparing, Attempt: 1,
				SourceServerID: run.ServerID, TargetServerID: "target", SourceSparkID: "node", TargetSparkID: "offline", Data: "{}",
			}
			if err := db.ORM().Create(&job).Error; err != nil {
				t.Fatal(err)
			}

			activity := s.deployment.Activity
			if err := activity.process(ctx, run); err != nil {
				t.Fatal(err)
			}

			saved, err := activity.Store.Run(ctx, run.ID)
			if err != nil || saved.State != execution.Failed || runtime.calls != 0 || saved.Message != "Server is reserved by a transfer or copy; this execution was skipped." {
				t.Fatal("reserved source was not protected", saved, runtime.calls, err)
			}
		})
	}
}

func TestUnknownCommandDispatchFailureRemainsInterrupted(t *testing.T) {
	s, _, runtime, owner := activityFixture(t)
	item := savedSchedule(t, s, owner, model.ServerActionCommand)
	runtime.fail = true

	run, err := s.RunNow(t.Context(), owner, item.ID, item.Revision)
	if err != nil || run.State != execution.Interrupted || run.Message != "Dispatch failed; verify server state before retrying." {
		t.Fatal("unknown dispatch failure was treated as a definite rejection", run, err)
	}
}
