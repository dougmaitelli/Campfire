package service

import (
	"context"
	"errors"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/shared/model"
)

// LifecycleActivity keeps run persistence and reconciliation outside runtime dispatch.
type LifecycleActivity interface {
	dispatchManual(context.Context, model.RuntimeRequest, func(context.Context, model.RuntimeRequest) (model.RuntimeStatus, error)) (model.RuntimeStatus, error)
	recordObservation(context.Context, string, model.RuntimeStatus) error
	checkExecution(context.Context, database.ScheduleRun) (Principal, error)
}

func (s *ActivityService) dispatchManual(ctx context.Context, request model.RuntimeRequest, dispatch func(context.Context, model.RuntimeRequest) (model.RuntimeStatus, error)) (model.RuntimeStatus, error) {
	run, err := s.BeginManual(ctx, request.ServerID, request.Action, request.Content)
	if err != nil {
		return model.RuntimeStatus{}, err
	}

	request.OperationID = run.ID
	status, err := dispatch(ctx, request)

	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()

	if err != nil {
		if recordErr := s.finish(recordCtx, run, execution.Interrupted, "Dispatch failed; verify server state before retrying."); recordErr != nil {
			return model.RuntimeStatus{}, errors.Join(err, recordErr)
		}

		return model.RuntimeStatus{}, err
	}

	if status.Busy {
		if err := s.Store.UpdateRun(recordCtx, run.ID, execution.Running, "", time.Now()); err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	if err := s.observe(recordCtx, run, status); err != nil {
		return model.RuntimeStatus{}, err
	}

	return status, nil
}

func (s *ActivityService) recordObservation(ctx context.Context, id string, status model.RuntimeStatus) error {
	if status.OperationID == "" {
		return nil
	}

	run, err := s.Store.Run(ctx, status.OperationID)
	if errors.Is(err, repository.ErrAccessNotFound) {
		return nil
	}

	if err != nil {
		return err
	}

	if run.ServerID == id && run.State == execution.Running && run.Action != database.ScheduleActionPlugin {
		return s.observe(ctx, run, status)
	}

	return nil
}
