package runtime

import (
	"context"
	"errors"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

// The caller holds e.mu and hands its maintenance read lock to the worker on success.
func (m *Manager) launchOperation(d model.Deployment, q model.RuntimeRequest, e *entry) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()

		e.Status.Busy, e.Status.FileSystemBusy = false, false

		return errors.New("runtime is shutting down")
	}

	m.wg.Add(1)

	m.mu.Unlock()
	operationCtx, cancel := context.WithTimeout(m.ctx, 45*time.Minute)
	e.cancel = cancel

	e.interrupted = false
	go m.run(operationCtx, cancel, d, q, e)

	return nil
}

func (m *Manager) progress(_ string, e *entry, text string) {
	e.mu.Lock()
	e.Status.Progress = text
	e.Status.WorkProgress = nil
	e.Status.OperationState = model.OperationRunning
	e.mu.Unlock()
}

func (m *Manager) run(ctx context.Context, cancel context.CancelFunc, d model.Deployment, q model.RuntimeRequest, e *entry) {
	defer m.maintenance.RUnlock()
	defer m.wg.Done()
	defer cancel()

	var err error

	var update runtimeOutcome

	switch q.Action {
	case model.ServerActionUpdateRuntime:
		update, err = m.updateRuntime(ctx, d, e)
	case model.ServerActionUpdate, model.ServerActionReinstall:
		err = m.reinstallMode(ctx, d, e, q.Action, q.Action == model.ServerActionReinstall && q.Content == "clean")
	case model.ServerActionBackup:
		archiveID := q.OperationID
		if q.ArchiveID != "" {
			if !utils.IsValidResourceID(q.ArchiveID) {
				err = errors.New("invalid backup artifact identity")
				break
			}

			archiveID = q.ArchiveID
		}

		err = m.backup(ctx, d, archiveID, e, q.BackupOptions)
	case model.ServerActionRestore:
		if q.BackupSource != nil {
			err = m.downloadBackup(ctx, d, q.Content, q.BackupSource, e)
		}

		if err == nil {
			err = m.restoreBackup(ctx, d, q.Content, e)
		}
	default:
		err = m.perform(ctx, d, q.Action, e)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.Status.Busy, e.Status.FileSystemBusy = e.InstallerCleanupPending, e.InstallerCleanupPending
	if e.InstallerCleanupPending {
		e.recovered.Store(false)
	}

	e.Status.Progress = "Complete"
	e.Status.OperationState = model.OperationSucceeded

	if err != nil {
		code := runtimeErrorCode(err)
		if code == model.RuntimeQuotaUnavailable {
			e.Status.DiskQuotaError, e.Status.DiskQuotaErrorCode = err.Error(), code
		} else {
			e.Status.Error, e.Status.ErrorCode = err.Error(), code
		}

		e.Status.Progress = "Failed"
		e.Status.OperationState = model.OperationFailed
	}

	if e.interrupted {
		e.Status.Error = "Installation interrupted by request."
		e.Status.ErrorCode = model.RuntimeOperationInterrupted
		e.Status.OperationState = model.OperationInterrupted
		e.Status.Progress = "Interrupted"
	}

	observeCtx, observeCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer observeCancel()

	status, observeErr := m.observe(observeCtx, d, e)
	if observeErr == nil {
		applyObservation(&e.Status, status)

		if e.Status.DiskQuotaErrorCode == "" {
			e.Status.DiskQuotaError = status.DiskQuotaError
			e.Status.DiskQuotaErrorCode = status.DiskQuotaErrorCode
		}
	} else {
		// Observation refreshes telemetry; it cannot invalidate a verified
		// update (or an unchanged pull). A later status poll retries it.
		e.Status.State, e.Status.Ready = model.RuntimeStateUnknown, false
		if e.Status.Error == "" && update.result == "" {
			e.Status.Error = "could not inspect Docker state"
			e.Status.ErrorCode = model.RuntimeDockerFailed
			e.Status.OperationState = model.OperationFailed
		}
	}

	if q.Action == model.ServerActionDelete && err == nil {
		e.Status.State = model.RuntimeStateDeleted
	}

	// observe may persist quota observations. Publish a successful selection
	// and its result only after observation, in the same atomic state write.
	var persistErr error

	if e.cancelingRuntimeUpdate() {
		if observeErr == nil && status.State == model.RuntimeStateStopped {
			persistErr = m.persistImageState(d.ServerID, e, e.RuntimeImageRef, e.RuntimeImageID, nil)
		} else {
			if err == nil {
				e.Status.Error, e.Status.ErrorCode = errRuntimeUnconfirmed.Error(), model.RuntimeOperationFailed
				e.Status.OperationState, e.Status.Progress = model.OperationFailed, "Failed"
			}

			persistErr = m.persist(d.ServerID, e)
		}
	} else if q.Action == model.ServerActionUpdateRuntime && !errors.Is(err, errRuntimeUnconfirmed) && (update.result != "" || m.ctx.Err() == nil) {
		if update.result != "" {
			e.Status.RuntimeUpdateResult = update.result
			e.Status.Progress = runtimeUpdateProgress(update.result)
		}

		if update.id == "" {
			update.ref, update.id = e.RuntimeImageRef, e.RuntimeImageID
		}

		persistErr = m.persistImageState(d.ServerID, e, update.ref, update.id, nil)
	} else {
		persistErr = m.persist(d.ServerID, e)
	}

	if persistErr != nil {
		e.Status.RuntimeUpdateResult = ""
		e.Status.Error = "could not persist runtime state"
		e.Status.ErrorCode = model.RuntimeOperationFailed
		e.Status.OperationState = model.OperationFailed
		e.Status.Progress = "Failed"
	}
}
