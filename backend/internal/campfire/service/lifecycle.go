package service

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/shared/validation"
)

var errConsoleCommandsUnsupported = validation.Detail(ErrInvalidServer, "lifecycle.console_unsupported")
var errServerNotReady = validation.Failure(ErrServerActive, "lifecycle.not_ready")

func requiresStableServer(action model.ServerAction) bool {
	return action == model.ServerActionRestart || action == model.ServerActionBackup
}

// ServerLifecycleService coordinates runtime actions with configuration delivery.
// Embedding keeps one server lock domain for edits, jobs and interactive actions.
type ServerLifecycleService struct {
	DeploymentService
	RuntimeObserver
	actions        RuntimeDispatcher
	files          FileDispatcher
	console        ConsoleDispatcher
	runtimeCheck   runtimeChecker
	jobCheck       capabilityChecker
	consoleCheck   consoleChecker
	MaxUploadBytes int64
	Activity       LifecycleActivity
	Backups        LifecycleBackups
}

// NewServerLifecycleService binds the transport interfaces once. The checks
// themselves still consult the current Spark session on every operation.
func NewServerLifecycleService(servers *ServerService, sparks *SparkService, embers *EmberService, remote ConfigurationDispatcher) *ServerLifecycleService {
	s := &ServerLifecycleService{DeploymentService: DeploymentService{Servers: servers, Sparks: sparks, Embers: embers, configuration: remote}}
	s.actions, _ = remote.(RuntimeDispatcher)
	s.files, _ = remote.(FileDispatcher)
	s.console, _ = remote.(ConsoleDispatcher)
	s.runtimeCheck, _ = remote.(runtimeChecker)
	s.jobCheck, _ = remote.(capabilityChecker)
	s.consoleCheck, _ = remote.(consoleChecker)

	return s
}

type runtimeChecker interface {
	CheckRuntime(string, model.RuntimeRequest) error
}

// LifecycleBackups resolves restores and holds the deletion guard until cleanup finishes.
type LifecycleBackups interface {
	Source(context.Context, string, string) (*model.BackupSource, error)
	BeforeServerDelete(context.Context, string) (func(), error)
}

// RuntimeDispatcher invokes the runtime over a Spark session.
type RuntimeDispatcher interface {
	Action(context.Context, string, model.RuntimeRequest) (model.RuntimeStatus, error)
}

// Action submits a lifecycle operation to the server's assigned Spark.
func (s *ServerLifecycleService) Action(ctx context.Context, id string, action model.ServerAction) (model.RuntimeStatus, error) {
	if action == model.ServerActionDelete || action == database.ScheduleActionPlugin {
		return model.RuntimeStatus{}, ErrInvalidServer
	}

	return s.runAction(ctx, id, action, "")
}

// Backup creates a snapshot with a mode chosen for this invocation.
func (s *ServerLifecycleService) Backup(ctx context.Context, id string, mode model.BackupMode) (model.RuntimeStatus, error) {
	return s.runAction(ctx, id, model.ServerActionBackup, string(mode.Normalized()))
}

func (s *ServerLifecycleService) backupOptions(ctx context.Context, id string, mode model.BackupMode) (model.BackupOptions, error) {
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
func (s *ServerLifecycleService) Reinstall(ctx context.Context, id string, mode model.ReinstallMode) (model.RuntimeStatus, error) {
	if !mode.Valid() {
		return model.RuntimeStatus{}, ErrInvalidServer
	}

	return s.runAction(ctx, id, model.ServerActionReinstall, string(mode))
}

// Restore restores a named archive on the server's saved execution node.
func (s *ServerLifecycleService) Restore(ctx context.Context, id, name string) (model.RuntimeStatus, error) {
	return s.runAction(ctx, id, model.ServerActionRestore, name)
}

// Console reads bounded logs or sends one line of game console input.
func (s *ServerLifecycleService) Console(ctx context.Context, id, content string, read bool) (model.RuntimeStatus, error) {
	action := model.ServerActionCommand
	if read {
		action = model.ServerActionLogs
	}

	return s.runAction(ctx, id, action, content)
}

func (s *ServerLifecycleService) runAction(ctx context.Context, id string, action model.ServerAction, content string) (model.RuntimeStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, err := s.lockServer(ctx, id)
	if err != nil {
		return model.RuntimeStatus{}, err
	}
	defer release()

	return s.runActionUnlocked(ctx, id, action, content)
}

func (s *ServerLifecycleService) runActionUnlocked(ctx context.Context, id string, action model.ServerAction, content string) (model.RuntimeStatus, error) {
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
			if err := s.Activity.recordObservation(ctx, id, status); err != nil {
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
					err = s.Activity.recordObservation(ctx, id, status)
				}

				return status, err
			}
		}
	}

	request := model.RuntimeRequest{ServerID: id, Action: action, Content: content}
	if !tracked {
		status, err := s.dispatchRequest(ctx, request)
		if err == nil && s.Activity != nil && action == model.ServerActionStatus {
			err = s.Activity.recordObservation(ctx, id, status)
		}

		return status, err
	}

	return s.Activity.dispatchManual(ctx, request, s.dispatchRequest)
}

func (s *ServerLifecycleService) checkRuntimeUpdate(ctx context.Context, id string, status model.RuntimeStatus) error {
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

func (s *ServerLifecycleService) executeTracked(ctx context.Context, run database.ScheduleRun) (model.RuntimeStatus, error) {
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

		if err := s.Activity.recordObservation(ctx, run.ServerID, status); err != nil {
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

func (s *ServerLifecycleService) dispatchRequest(ctx context.Context, request model.RuntimeRequest) (model.RuntimeStatus, error) {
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

	if s.actions == nil {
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

	if checker := s.runtimeCheck; checker != nil {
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

	s.beforeRuntimeAction(request)

	status, err := s.actions.Action(ctx, node.ID, request)
	if err != nil {
		s.invalidateStatus(id)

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

	return s.observeRuntime(ctx, server, node, action, status)
}

// Delete removes the node runtime before releasing resource and port reservations.
func (s *ServerLifecycleService) Delete(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, lockErr := s.lockServer(ctx, id)
	if lockErr != nil {
		return lockErr
	}
	defer release()

	if checker := s.runtimeCheck; checker != nil {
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

	s.invalidateStatus(id)
	s.forgetDelivery(id)

	return nil
}
