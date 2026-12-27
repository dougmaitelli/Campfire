package runtime

import (
	"context"
	"errors"

	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

func powerTransition(state model.RuntimeState) bool {
	return state == model.RuntimeStateStarting || state == model.RuntimeStateStopping || state == model.RuntimeStateRestarting
}

// Execute starts a bounded asynchronous operation, or returns current Docker state.
func (m *Manager) Execute(ctx context.Context, d model.Deployment, q model.RuntimeRequest) (result model.RuntimeStatus, resultErr error) {
	if !m.maintenance.TryRLock() {
		return model.RuntimeStatus{}, errors.New("node cleanup is in progress; retry after it finishes")
	}

	release := true
	defer func() {
		if release {
			m.maintenance.RUnlock()
		}
	}()

	if err := ctx.Err(); err != nil {
		return model.RuntimeStatus{}, err
	}

	if !utils.IsValidResourceID(q.ServerID) || q.ServerID != d.ServerID {
		return model.RuntimeStatus{}, errors.New("invalid server identity")
	}

	defer func() {
		if resultErr == nil && q.Action == model.ServerActionStatus {
			result.Crashes, result.CrashMonitorError = m.crashSnapshot(q.ServerID)
		}
	}()

	if d.Ember.Installer.IsSteamCMD() {
		defer func() { result.SteamCMD = true }()

		if q.Action.IsInstallerAction() && !m.SupportsSteamCMD() {
			return model.RuntimeStatus{}, errors.New("SteamCMD installer unavailable on this Spark")
		}
	}

	if q.Action == model.ServerActionReinstall && q.Content != "" && q.Content != "keep" && q.Content != "clean" {
		return model.RuntimeStatus{}, errors.New("invalid reinstall mode")
	}

	if q.Action == model.ServerActionMetrics {
		return m.queryMetrics(ctx, &d)
	}

	e, err := m.load(q.ServerID)
	if err != nil {
		return m.loadErrorStatus(&q, err)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	// Older state files only recorded the failed operation and installation flag.
	if !e.Installed && d.Ember.Installer.IsSteamCMD() && e.Status.Operation == model.ServerActionUpdate && !e.Status.Busy && e.Status.OperationState != model.OperationSucceeded && !e.UpdateIncomplete {
		e.UpdateIncomplete = true
		if err := m.persist(q.ServerID, e); err != nil {
			return model.RuntimeStatus{}, err
		}
	}
	defer func() {
		m.populateUpdateStatusLocked(&d, q.Action, e, &result, resultErr)
	}()

	if e.UpdateIncomplete && (q.Action == model.ServerActionInstall || q.Action == model.ServerActionStart || q.Action == model.ServerActionRestart || q.Action == model.ServerActionUpdateRuntime) {
		return model.RuntimeStatus{}, errors.New("game update incomplete; retry update or reinstall")
	}

	if transfer, err := m.localTransfer(q.ServerID); err != nil {
		return model.RuntimeStatus{}, err
	} else if transfer != nil && !transfer.allowsOperations() {
		if q.Action != model.ServerActionStatus && q.Action != model.ServerActionLogs {
			return model.RuntimeStatus{}, errors.New("server is locked for a Spark transfer")
		}

		if q.Action == model.ServerActionStatus {
			status, err := m.observe(ctx, d, e)
			status.Busy = transfer.State != model.JobStateRetired && transfer.State != model.JobStateDiscarded
			status.FileSystemBusy = true
			status.Progress, status.Operation, status.OperationID = "Spark transfer: "+string(transfer.State), model.ServerActionTransfer, transfer.ID
			status.Error = transfer.Error

			return status, err
		}
	}

	switch q.Action {
	case model.ServerActionStatus:
		return m.queryStatusLocked(ctx, &d, e)
	case model.ServerActionLogs:
		return m.queryLogsLocked(ctx, d.ServerID, e)
	case model.ServerActionCommand:
		if err := m.sendCommand(ctx, d.ServerID, q.Content); err != nil {
			return model.RuntimeStatus{}, err
		}

		return e.Status, nil
	case model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionUpdateRuntime, model.ServerActionReinstall, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionDelete, model.ServerActionBackup, model.ServerActionRestore:
	default:
		return model.RuntimeStatus{}, errors.New("unsupported runtime operation")
	}

	if !utils.IsValidResourceID(q.OperationID) {
		return model.RuntimeStatus{}, errors.New("operation ID is required")
	}

	if q.OperationID == e.Status.OperationID {
		return e.Status, nil
	}

	if e.Status.CanInterruptInstaller(q.Action) {
		m.interruptInstallerLocked(ctx, d.ServerID, q.Action, e)
		return e.Status, nil
	}

	phase, err := m.operationPhaseLocked(ctx, &d, &q, e)
	if err != nil {
		return model.RuntimeStatus{}, err
	}

	if err := m.queueOperationLocked(&q, e, phase); err != nil {
		return model.RuntimeStatus{}, err
	}

	if err := m.launchOperation(d, q, e); err != nil {
		return model.RuntimeStatus{}, err
	}

	release = false

	return e.Status, nil
}

// interruptInstallerLocked drops e.mu while stopping the installer and returns with it held.
func (m *Manager) interruptInstallerLocked(ctx context.Context, id string, action model.ServerAction, e *entry) {
	e.interrupted = true
	cancel := e.cancel
	e.mu.Unlock()

	stop := ContainerStop{ServerID: id, Installer: true, TimeoutSeconds: 10}
	if action == model.ServerActionKill {
		stop.Signal, stop.TimeoutSeconds = "SIGKILL", 0
	}
	// Cleanup removes the container even if stopping fails or preparation
	// has not created it yet. Keep it until then to preserve its output.
	_ = m.containers().StopContainer(ctx, stop)

	cancel()
	e.mu.Lock()
}

func (m *Manager) operationPhaseLocked(ctx context.Context, d *model.Deployment, q *model.RuntimeRequest, e *entry) (model.RuntimeState, error) {
	if e.Status.Busy {
		return "", errors.New("another server operation is in progress")
	}

	if e.PendingRuntimeUpdate != nil && q.Action != model.ServerActionStop && q.Action != model.ServerActionKill && q.Action != model.ServerActionDelete {
		return "", errRuntimeUnconfirmed
	}

	if q.Action.LocksFileSystem() {
		if err := e.checkMaintenanceScansLocked(ctx); err != nil {
			return "", err
		}
	}

	if q.Action.LocksFileSystem() && m.fileOperations.Active(q.ServerID) {
		return "", errors.New("wait for extraction to finish or cancel it before starting this server operation")
	}

	if q.Action == model.ServerActionRestore && !backupName(q.Content) {
		return "", errors.New("select a valid backup")
	}

	// A failed maintenance retry may have no installed game or container.
	// Only an installed SteamCMD game can be updated while running.
	liveUpdate := q.Action == model.ServerActionUpdate && e.Installed && d.Ember.Installer.IsSteamCMD()
	if q.Action == model.ServerActionRestore || (q.Action.IsInstallerAction() && !liveUpdate) {
		if err := m.backupStopped(ctx, d.ServerID); err != nil {
			return "", err
		}
	}

	if !e.Installed && q.Action != model.ServerActionInstall && q.Action != model.ServerActionDelete && q.Action != model.ServerActionRestore {
		maintenance := q.Action == model.ServerActionUpdate || q.Action == model.ServerActionReinstall
		if !maintenance || (!e.UpdateIncomplete && !e.Status.FailedMaintenance()) {
			return "", errors.New("install the server first")
		}
	}

	if q.Action == model.ServerActionInstall && e.Installed {
		return "", errors.New("server is already installed")
	}

	phase := map[model.ServerAction]model.RuntimeState{model.ServerActionInstall: model.RuntimeStateInstalling, model.ServerActionUpdate: model.RuntimeStateUpdating, model.ServerActionReinstall: model.RuntimeStateReinstalling, model.ServerActionStart: model.RuntimeStateStarting, model.ServerActionStop: model.RuntimeStateStopping, model.ServerActionRestart: model.RuntimeStateRestarting, model.ServerActionKill: model.RuntimeStateStopping, model.ServerActionDelete: model.RuntimeStateDeleting}[q.Action]
	switch {
	case liveUpdate, q.Action == model.ServerActionRestart, q.Action == model.ServerActionBackup, q.Action == model.ServerActionUpdateRuntime:
		status, err := m.observe(ctx, *d, e)
		if err != nil {
			return "", err
		}

		if !status.StoppedOrReady() {
			if q.Action == model.ServerActionUpdateRuntime {
				return "", errors.New("wait for the server to finish starting or stop it before updating the runtime image")
			}

			return "", errors.New("wait for the server to finish starting or stop it before this operation")
		}

		if q.Action == model.ServerActionBackup || q.Action == model.ServerActionUpdateRuntime {
			phase = status.State
		}
	case q.Action == model.ServerActionRestore:
		phase = model.RuntimeStateStopped
	}

	return phase, nil
}

func (m *Manager) queueOperationLocked(q *model.RuntimeRequest, e *entry, phase model.RuntimeState) error {
	e.uploadQuotaMB = nil

	e.hostConsole = nil

	// With a journal, the saved Stop/Kill operation is cancellation intent.
	// Keep both until Docker confirms shutdown, including across Spark restarts.
	previousStatus, journal := e.Status, e.PendingRuntimeUpdate
	if q.Action == model.ServerActionDelete {
		e.PendingRuntimeUpdate = nil
	}

	e.Status = model.RuntimeStatus{ServerID: q.ServerID, State: phase, OperationID: q.OperationID, Operation: q.Action, OperationState: model.OperationQueued, Progress: "Queued", Busy: true, FileSystemBusy: q.Action.LocksFileSystem()}

	if powerTransition(phase) {
		e.Status.RestartRequired = previousStatus.RestartRequired
	}

	if err := m.persist(q.ServerID, e); err != nil {
		if errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
			// The new intent is already visible, but no worker was launched.
			e.Status.Busy, e.Status.FileSystemBusy = false, false
			e.Status.OperationState, e.Status.Progress = model.OperationFailed, "Failed"
			e.Status.Error, e.Status.ErrorCode = "could not synchronize runtime state", model.RuntimeOperationFailed
		} else {
			e.Status, e.PendingRuntimeUpdate = previousStatus, journal
		}

		return err
	}

	return nil
}
