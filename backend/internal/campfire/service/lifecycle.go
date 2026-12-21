package service

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/shared/validation"
)

var errConsoleCommandsUnsupported = validation.Detail(ErrInvalidServer, "lifecycle.console_unsupported")
var errServerNotReady = validation.Failure(ErrServerActive, "lifecycle.not_ready")

func requiresStableServer(action model.ServerAction) bool {
	return action == model.ServerActionRestart || action == model.ServerActionBackup
}

// RuntimeDispatcher invokes the runtime over a Spark session.
type RuntimeDispatcher interface {
	Action(context.Context, string, model.RuntimeRequest) (model.RuntimeStatus, error)
}

// Action submits a lifecycle operation to the server's assigned Spark.
func (s *DeploymentService) Action(ctx context.Context, id string, action model.ServerAction) (model.RuntimeStatus, error) {
	if action == model.ServerActionDelete || action == database.ScheduleActionPlugin {
		return model.RuntimeStatus{}, ErrInvalidServer
	}

	return s.runAction(ctx, id, action, "")
}

// Backup creates a snapshot with a mode chosen for this invocation.
func (s *DeploymentService) Backup(ctx context.Context, id string, mode model.BackupMode) (model.RuntimeStatus, error) {
	return s.runAction(ctx, id, model.ServerActionBackup, string(mode.Normalized()))
}

func (s *DeploymentService) backupOptions(ctx context.Context, id string, mode model.BackupMode) (model.BackupOptions, error) {
	options := model.BackupOptions{Mode: mode.Normalized()}

	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		return options, err
	}

	ember, err := s.Embers.Get(ctx, server.EmberID)
	if err != nil {
		return options, err
	}

	options.EmberRevision = ember.Revision
	if !ember.ServerNeedsEmberReview(server) {
		options.Definition = model.NewBackupDefinition(server, ember)
	}

	if options.Mode == model.BackupModeSavedata {
		options.Paths = ember.SavedataPaths
	}

	if err := options.Validate(); err != nil {
		return options, validation.Detail(ErrInvalidServer, "diagnostic.cause", err)
	}

	return options, nil
}

// Reinstall reruns the installer, optionally clearing game files first.
func (s *DeploymentService) Reinstall(ctx context.Context, id string, mode model.ReinstallMode) (model.RuntimeStatus, error) {
	if !mode.Valid() {
		return model.RuntimeStatus{}, ErrInvalidServer
	}

	return s.runAction(ctx, id, model.ServerActionReinstall, string(mode))
}

// Restore restores a named archive on the server's saved execution node.
func (s *DeploymentService) Restore(ctx context.Context, id, name string) (model.RuntimeStatus, error) {
	return s.runAction(ctx, id, model.ServerActionRestore, name)
}

// Console reads bounded logs or sends one line of game console input.
func (s *DeploymentService) Console(ctx context.Context, id, content string, read bool) (model.RuntimeStatus, error) {
	action := model.ServerActionCommand
	if read {
		action = model.ServerActionLogs
	}

	return s.runAction(ctx, id, action, content)
}

func (s *DeploymentService) runAction(ctx context.Context, id string, action model.ServerAction, content string) (model.RuntimeStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, err := s.lockServer(ctx, id)
	if err != nil {
		return model.RuntimeStatus{}, err
	}
	defer release()

	return s.runActionUnlocked(ctx, id, action, content)
}

func (s *DeploymentService) runActionUnlocked(ctx context.Context, id string, action model.ServerAction, content string) (model.RuntimeStatus, error) {
	if action != model.ServerActionStatus && action != model.ServerActionLogs && action != model.ServerActionDelete {
		if err := s.guardServer(ctx, id); err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	tracked := s.Activity != nil && action != model.ServerActionLogs && action != model.ServerActionStatus && action != model.ServerActionCommand

	requiresStatus := requiresStableServer(action) || action == model.ServerActionRestore ||
		action == model.ServerActionUpdate || action == model.ServerActionReinstall || action == model.ServerActionUpdateRuntime
	if tracked || requiresStatus || action == model.ServerActionInstall {
		status, err := s.dispatchRequest(ctx, model.RuntimeRequest{ServerID: id, Action: model.ServerActionStatus})
		if err != nil && requiresStatus {
			return model.RuntimeStatus{}, err
		}

		if err == nil && tracked {
			if err := s.recordObservation(ctx, id, status); err != nil {
				return model.RuntimeStatus{}, err
			}

			if status.Busy && status.Operation == model.ServerActionUpdateRuntime {
				return model.RuntimeStatus{}, validation.Failure(ErrServerActive, "lifecycle.busy")
			}
		}

		if err == nil && status.RuntimeRecoveryPending && action != model.ServerActionStop && action != model.ServerActionKill && action != model.ServerActionDelete {
			return model.RuntimeStatus{}, validation.Failure(ErrServerActive, "lifecycle.runtime_recovery_pending")
		}

		if requiresStableServer(action) && !status.StoppedOrReady() {
			return model.RuntimeStatus{}, errServerNotReady
		}

		switch action {
		case model.ServerActionRestore:
			if status.State != model.RuntimeStateStopped && status.State != model.RuntimeStateNotInstalled && status.State != model.RuntimeStateDeleted {
				return model.RuntimeStatus{}, validation.Failure(ErrServerActive, "lifecycle.restore_stopped")
			}
		case model.ServerActionInstall:
			// A first installation may precede configuration delivery. Spark
			// repeats the incomplete-update guard under its entry lock.
			if err == nil && status.UpdateIncomplete {
				return model.RuntimeStatus{}, validation.Detail(ErrInvalidServer, "lifecycle.update_incomplete")
			}
		case model.ServerActionUpdate, model.ServerActionReinstall:
			if status.Busy {
				return model.RuntimeStatus{}, ErrServerActive
			}

			retry := status.State == model.RuntimeStateNotInstalled && (status.UpdateIncomplete || status.FailedMaintenance())
			if !retry && (status.State == model.RuntimeStateNotInstalled || status.State == model.RuntimeStateDeleted) {
				return model.RuntimeStatus{}, validation.Detail(ErrInvalidServer, "lifecycle.install_required")
			}

			if retry || status.State == model.RuntimeStateStopped {
				break
			}

			if action != model.ServerActionUpdate || !status.SteamCMD {
				return model.RuntimeStatus{}, ErrServerActive
			}

			if !status.RunningAndReady() {
				return model.RuntimeStatus{}, errServerNotReady
			}
		case model.ServerActionUpdateRuntime:
			if err := s.checkRuntimeUpdate(ctx, id, status); err != nil {
				return model.RuntimeStatus{}, err
			}
		case model.ServerActionStop, model.ServerActionKill:
			if err == nil && status.Busy && (status.Operation == model.ServerActionInstall || status.Operation == model.ServerActionReinstall || status.Operation == model.ServerActionUpdate) {
				status, err := s.dispatchRequest(ctx, model.RuntimeRequest{ServerID: id, Action: action, Content: content})
				if err == nil {
					err = s.recordObservation(ctx, id, status)
				}

				return status, err
			}
		}
	}

	request := model.RuntimeRequest{ServerID: id, Action: action, Content: content}
	if !tracked {
		status, err := s.dispatchRequest(ctx, request)
		if err == nil && s.Activity != nil && action == model.ServerActionStatus {
			err = s.recordObservation(ctx, id, status)
		}

		return status, err
	}

	run, err := s.Activity.BeginManual(ctx, id, action, content)
	if err != nil {
		return model.RuntimeStatus{}, err
	}

	request.OperationID = run.ID
	status, err := s.dispatchRequest(ctx, request)

	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()

	if err != nil {
		if recordErr := s.Activity.finish(recordCtx, run, execution.Interrupted, "Dispatch failed; verify server state before retrying."); recordErr != nil {
			return model.RuntimeStatus{}, errors.Join(err, recordErr)
		}

		return model.RuntimeStatus{}, err
	}

	if status.Busy {
		if err := s.Activity.Store.UpdateRun(recordCtx, run.ID, execution.Running, "", time.Now()); err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	if err := s.Activity.observe(recordCtx, run, status); err != nil {
		return model.RuntimeStatus{}, err
	}

	return status, nil
}

func (s *DeploymentService) checkRuntimeUpdate(ctx context.Context, id string, status model.RuntimeStatus) error {
	switch {
	case status.Busy:
		return validation.Failure(ErrServerActive, "lifecycle.busy")
	case status.UpdateIncomplete:
		return validation.Detail(ErrInvalidServer, "lifecycle.update_incomplete")
	case !status.StoppedOrReady():
		return validation.Detail(ErrInvalidServer, "lifecycle.runtime_install_required")
	case status.CanUpdateRuntime:
		return nil
	}

	// Only resolve the reason on rejection. A missing eligibility flag from
	// an older Spark must never fall through to configuration delivery.
	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		return err
	}

	node, err := s.Sparks.Get(ctx, server.SparkID)
	if err != nil {
		return err
	}

	if node.Protocol > 0 {
		if err := protocol.Require(node.Capabilities, protocol.CapabilityUpdateRuntime); err != nil {
			return errors.Join(ErrDeploymentUnavailable, err)
		}
	}

	if needsDeployment(server) {
		return validation.Failure(ErrServerConflict, "lifecycle.sync_required")
	}

	return validation.Detail(ErrInvalidServer, "lifecycle.runtime_install_required")
}

func (s *DeploymentService) recordObservation(ctx context.Context, id string, status model.RuntimeStatus) error {
	if status.OperationID == "" {
		return nil
	}

	run, err := s.Activity.Store.Run(ctx, status.OperationID)
	if errors.Is(err, repository.ErrAccessNotFound) {
		return nil
	}

	if err != nil {
		return err
	}

	if run.ServerID == id && run.State == execution.Running && run.Action != database.ScheduleActionPlugin {
		return s.Activity.observe(ctx, run, status)
	}

	return nil
}

func (s *DeploymentService) executeTracked(ctx context.Context, run database.ScheduleRun) (model.RuntimeStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, err := s.lockServer(ctx, run.ServerID)
	if err != nil {
		return model.RuntimeStatus{}, err
	}
	defer release()

	if err := s.guardServer(ctx, run.ServerID); err != nil {
		return model.RuntimeStatus{}, err
	}

	if status, err := s.dispatchRequest(ctx, model.RuntimeRequest{ServerID: run.ServerID, Action: model.ServerActionStatus}); err == nil {
		if run.OnlyWhenRunning && !status.RunningAndReady() {
			return model.RuntimeStatus{}, errServerNotRunning
		}

		if err := s.recordObservation(ctx, run.ServerID, status); err != nil {
			return model.RuntimeStatus{}, err
		}

		if status.Busy || status.RuntimeRecoveryPending {
			return model.RuntimeStatus{}, ErrServerActive
		}

		if requiresStableServer(run.Action) && !status.StoppedOrReady() {
			return model.RuntimeStatus{}, errServerNotReady
		}
	} else if run.PluginID != "" && errors.Is(err, agents.ErrDisconnected) {
		// Only the status request may have reached Spark, never the mutation.
		return model.RuntimeStatus{}, agents.ErrDisconnectedBeforeSend
	} else if run.OnlyWhenRunning || requiresStableServer(run.Action) {
		return model.RuntimeStatus{}, err
	}

	content := run.Content
	if run.Action == model.ServerActionBackup {
		content = string(run.BackupMode.Normalized())
	}

	// The lock serializes server mutations, not changes to the actor or
	// plugin grant. Recheck both after the potentially slow status RPC.
	if _, err := s.Activity.checkExecution(ctx, run); err != nil {
		return model.RuntimeStatus{}, err
	}

	return s.dispatchRequest(ctx, model.RuntimeRequest{ServerID: run.ServerID, Action: run.Action, Content: content, OperationID: run.ID, BackupOptions: model.BackupOptions{StopServer: run.Action == model.ServerActionBackup && run.BackupStopServer}})
}

func configureUpgradeRequired(node model.Spark) bool {
	return node.Protocol > 0 && !slices.Contains(node.Capabilities, protocol.CapabilityConfigure)
}

// Saved settings can differ from Spark's deployment. Only missing delivery or
// an allocation change makes the stored deployment unsafe to run.
func needsDeployment(server model.Server) bool {
	return server.EmberHash == "" || server.AllocationSyncRequired()
}

func (s *DeploymentService) dispatchRequest(ctx context.Context, request model.RuntimeRequest) (model.RuntimeStatus, error) {
	id, action, content := request.ServerID, request.Action, request.Content
	switch action {
	case model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionUpdateRuntime, model.ServerActionReinstall, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionDelete, model.ServerActionStatus, model.ServerActionLogs, model.ServerActionCommand, model.ServerActionBackup, model.ServerActionRestore:
	default:
		return model.RuntimeStatus{}, ErrInvalidServer
	}

	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		return model.RuntimeStatus{}, err
	}

	if action == model.ServerActionCommand && !server.ConsoleCommands {
		return model.RuntimeStatus{}, errConsoleCommandsUnsupported
	}

	node, err := s.Sparks.Get(ctx, server.SparkID)
	if err != nil {
		return model.RuntimeStatus{}, err
	}

	if node.Disabled {
		return model.RuntimeStatus{}, ErrDeploymentUnavailable
	}

	dispatch := s.Remote

	runtime, ok := dispatch.(RuntimeDispatcher)
	if !ok {
		return model.RuntimeStatus{}, ErrDeploymentUnavailable
	}

	if action == model.ServerActionBackup {
		stopServer := request.BackupOptions.StopServer

		request.BackupOptions, err = s.backupOptions(ctx, id, model.BackupMode(content))
		if err != nil {
			return model.RuntimeStatus{}, err
		}

		request.BackupOptions.StopServer = stopServer
		request.Content = ""
	}

	if action == model.ServerActionRestore && s.Backups != nil {
		request.BackupSource, err = s.Backups.Source(ctx, id, content)
		if err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	if checker, ok := dispatch.(interface {
		CheckRuntime(string, model.RuntimeRequest) error
	}); ok {
		if err := checker.CheckRuntime(node.ID, request); err != nil {
			return model.RuntimeStatus{}, errors.Join(ErrDeploymentUnavailable, err)
		}
	}

	var needsSync bool

	switch action {
	case model.ServerActionInstall:
		needsSync = true
	case model.ServerActionBackup:
		needsSync = request.BackupOptions.StopServer
	case model.ServerActionRestore:
		needsSync = !server.EmberReviewRequired
		fallthrough
	case model.ServerActionStart, model.ServerActionRestart, model.ServerActionUpdate, model.ServerActionReinstall, model.ServerActionUpdateRuntime:
		if !needsSync && needsDeployment(server) {
			return model.RuntimeStatus{}, validation.Failure(ErrServerConflict, "lifecycle.sync_required")
		}
	}

	if needsSync {
		if _, err := s.sync(ctx, id); err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	if action != model.ServerActionStatus && action != model.ServerActionLogs && action != model.ServerActionCommand {
		if request.OperationID == "" {
			request.OperationID = rand.Text()
		}
	}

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

	status, err := runtime.Action(ctx, node.ID, request)
	if err != nil {
		s.mu.Lock()
		delete(s.statuses, id)
		s.mu.Unlock()

		return model.RuntimeStatus{}, errors.Join(ErrDeploymentUnavailable, err)
	}

	if action == model.ServerActionStatus && server.RetainedReservation != nil && !configureUpgradeRequired(node) {
		if err := s.reconcileReservation(ctx, server, status); err != nil {
			return model.RuntimeStatus{}, err
		}
		// Older Sparks cannot report an accounting-only limit or confirm zero.
		// Explain why capacity stays held rather than implying a successful shrink.
		if !status.Busy && !status.RestartRequired && status.State == model.RuntimeStateRunning && server.RetainedReservation.DiskMB > server.DiskMB && status.VerifiedDiskMB == nil && !status.DiskQuotaEnforced && s.acknowledged(server) {
			if status.DiskQuotaError != "" {
				status.DiskQuotaError += " "
			}

			status.DiskQuotaError += "The previous disk reservation is still held. Update Spark and restart the server with the saved allocation to confirm the change."
			status.DiskQuotaErrorCode = model.RuntimeQuotaUnavailable
		}
	}

	if action == model.ServerActionStatus && s.Copies != nil {
		jobs, err := s.Copies.Store.ActiveForServer(ctx, id)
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

// CachedState supplies the latest observed state without blocking collection requests.
func (s *DeploymentService) CachedState(id string) model.RuntimeState {
	s.mu.Lock()
	defer s.mu.Unlock()

	if status, ok := s.statuses[id]; ok && time.Since(s.observed[id]) < 10*time.Second {
		return status.State
	}

	return model.RuntimeStateUnknown
}

// Delete removes the node runtime before releasing resource and port reservations.
func (s *DeploymentService) Delete(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, lockErr := s.lockServer(ctx, id)
	if lockErr != nil {
		return lockErr
	}
	defer release()

	if checker, ok := s.Remote.(interface {
		CheckRuntime(string, model.RuntimeRequest) error
	}); ok {
		server, err := s.Servers.Get(ctx, id)
		if err != nil {
			return err
		}

		if err := checker.CheckRuntime(server.SparkID, model.RuntimeRequest{ServerID: id, Action: model.ServerActionDelete}); err != nil {
			return errors.Join(ErrDeploymentUnavailable, err)
		}
	}

	if s.Backups != nil {
		releaseBackups, err := s.Backups.BeforeServerDelete(ctx, id)
		if err != nil {
			return err
		}
		defer releaseBackups()
	}

	// Delete by ID using Spark's saved placement, never the next deployment.
	if err := s.Servers.store.BeginDeletion(ctx, id); err != nil {
		return err
	}

	status, err := s.runActionUnlocked(ctx, id, model.ServerActionDelete, "")
	if err != nil {
		return err
	}

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for status.Busy {
		select {
		case <-ctx.Done():
			return errors.Join(ErrDeploymentUnavailable, ctx.Err())
		case <-ticker.C:
		}

		status, err = s.runActionUnlocked(ctx, id, model.ServerActionStatus, "")
		if err != nil {
			return err
		}
	}

	if status.Error != "" || status.State != model.RuntimeStateDeleted {
		return ErrDeploymentUnavailable
	}

	if err := s.Servers.Delete(ctx, id); err != nil {
		return err
	}

	s.mu.Lock()
	delete(s.statuses, id)
	delete(s.observed, id)
	s.mu.Unlock()

	return nil
}
