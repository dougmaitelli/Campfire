package service

import (
	"context"
	"slices"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// CrashTracker records runtime reports and expires old observations.
type CrashTracker interface {
	Observe(context.Context, string, string, []model.CrashRecord) error
	Prune(context.Context) error
}

// RuntimeObserver applies panel visibility rules before publishing status.
type RuntimeObserver struct {
	runtimeStatusCache
	History      *ResourceHistoryService
	ActiveCopies ActiveCopyReader
	gameObservations
	ObserveLogAlerts func(context.Context, string, string, *model.LogObservation) error
	Crashes          CrashTracker
}

// Shared by the resource sampler and lifecycle so both observe the same game binding.
type gameObservations struct{ gameState *GameIntegrationService }

// WithGameState configures game state tracking before the service starts.
func (s *RuntimeObserver) WithGameState(games *GameIntegrationService) *RuntimeObserver {
	s.gameState = games
	return s
}

func (s *gameObservations) beforeRuntimeAction(request model.RuntimeRequest) {
	id, action := request.ServerID, request.Action
	if s.gameState != nil {
		if action == model.ServerActionBackup && request.BackupOptions.StopServer {
			s.gameState.Invalidate(id)
		}

		// A runtime pull may leave the container untouched. Let the metrics
		// sampler invalidate game state only if it observes a stop or restart.
		switch action {
		case model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionReinstall, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionDelete, model.ServerActionRestore:
			s.gameState.Invalidate(id)
		}
	}
}

func (s *RuntimeObserver) observeRuntime(ctx context.Context, server model.Server, node model.Spark, action model.ServerAction, status model.RuntimeStatus) (model.RuntimeStatus, error) {
	id := server.ID
	if action == model.ServerActionStatus && s.ActiveCopies != nil {
		jobs, err := s.ActiveCopies.ActiveForServer(ctx, id)
		if err != nil {
			return model.RuntimeStatus{}, err
		}

		for _, job := range jobs {
			if job.TargetServerID == id {
				status.Busy, status.Ready = true, false
				status.Progress, status.Error = "Server copy: "+string(job.Step), job.Error

				status.OperationState = model.OperationRunning
				if job.Status == model.JobFailed {
					status.OperationState = model.OperationFailed
				}

				break
			}
		}
	}

	if status.CanUpdateRuntime && (needsDeployment(server) || (node.Protocol > 0 && !slices.Contains(node.Capabilities, protocol.CapabilityUpdateRuntime))) {
		status.CanUpdateRuntime = false
	}

	if s.Crashes != nil {
		if err := s.Crashes.Observe(ctx, node.ID, id, status.Crashes); err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	if s.ObserveLogAlerts != nil {
		if err := s.ObserveLogAlerts(ctx, node.ID, id, status.LogObservation); err != nil {
			return model.RuntimeStatus{}, err
		}
	}
	// Matching evidence is retrieved through its own permission-checked API.
	if status.LogObservation != nil {
		status.LogMonitorError = status.LogObservation.Error
	}

	status = status.ForPanel()

	if action != model.ServerActionLogs && action != model.ServerActionCommand {
		s.cacheStatus(node.ID, status)
	}

	return status, nil
}
