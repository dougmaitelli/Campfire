package runtime

import (
	"context"
	"errors"
	"strings"
	"time"

	"campfire/internal/shared/model"
)

func (m *Manager) queryMetrics(ctx context.Context, d *model.Deployment) (model.RuntimeStatus, error) {
	usage, err := m.Measure(ctx, *d)

	busy, fileSystemBusy := true, true
	if state, loadErr := m.loadState(d.ServerID); err == nil && loadErr == nil && state.mu.TryLock() {
		busy, fileSystemBusy = state.Status.Busy, state.Status.FileSystemBusy
		state.mu.Unlock()
	}

	return model.RuntimeStatus{ServerID: d.ServerID, State: usage.State, Busy: busy, FileSystemBusy: fileSystemBusy, Metrics: &usage}, err
}

func (m *Manager) loadErrorStatus(q *model.RuntimeRequest, err error) (model.RuntimeStatus, error) {
	if q.Action == model.ServerActionStatus && (errors.Is(err, errInstallerRecovery) || errors.Is(err, errImageMigration) || m.unresolvedImage(q.ServerID) != "") {
		if m.unresolvedImage(q.ServerID) != "" {
			err = errImageMigration
		}

		return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateUnknown, Busy: true, FileSystemBusy: true, Error: err.Error(), ErrorCode: runtimeErrorCode(err)}, nil
	}

	if q.Action == model.ServerActionStatus && errors.Is(err, errRestoreRecovery) {
		return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateUnknown, Error: err.Error(), ErrorCode: runtimeErrorCode(err)}, nil
	}

	return model.RuntimeStatus{}, err
}

func (m *Manager) populateUpdateStatusLocked(d *model.Deployment, action model.ServerAction, e *entry, result *model.RuntimeStatus, resultErr error) {
	result.UpdateIncomplete = e.UpdateIncomplete
	result.RuntimeRecoveryPending = e.PendingRuntimeUpdate != nil && !e.Status.Busy

	result.CanUpdateRuntime = e.Installed && !e.UpdateIncomplete && !result.RuntimeRecoveryPending

	if resultErr != nil {
		return
	}

	// A retried power request can return the completed operation instead
	// of a transition. Both replies replace the panel's last status.
	switch action {
	case model.ServerActionStatus, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill:
		var app uint32
		if d.Ember.Installer.IsSteamCMD() {
			app = d.Ember.Installer.AppID
		}

		trackGame := powerTransition(result.State) || (result.State == model.RuntimeStateRunning && !result.Busy)
		result.GameUpdateAvailable = m.steam.observe(d.ServerID, app, app != 0 && trackGame && m.SupportsSteamCMD(), time.Now())
		result.RuntimeUpdateAvailable = m.runtimeUpdateAvailable(*d, e, *result)
	}
}

func (m *Manager) queryStatusLocked(ctx context.Context, d *model.Deployment, e *entry) (model.RuntimeStatus, error) {
	if e.Status.Busy {
		status := e.Status
		status.LogObservation, _, _ = m.logSnapshot(d.ServerID)

		return status, nil
	}

	status, err := m.observe(ctx, *d, e)
	if err != nil {
		if e.PendingRuntimeUpdate != nil {
			status = e.Status
			status.State, status.Ready = model.RuntimeStateUnknown, false

			return status, nil
		}

		return model.RuntimeStatus{}, err
	}

	applyObservation(&e.Status, status)
	e.Status.LogObservation = status.LogObservation
	e.Status.DiskQuotaError = status.DiskQuotaError
	e.Status.DiskQuotaErrorCode = status.DiskQuotaErrorCode

	return e.Status, nil
}

func (m *Manager) queryLogsLocked(ctx context.Context, id string, e *entry) (model.RuntimeStatus, error) {
	name, lookupErr := m.consoleContainer(ctx, id, e.pendingConsole(), false)
	result := e.Status

	if lookupErr == nil && name != "" {
		var err error

		result.Logs, err = m.containers().ContainerLogs(ctx, name, LogWindow{Tail: consolePreloadLines})

		return result, err
	}

	data, err := m.retainedConsole(ctx, id, e, lookupErr)
	if err != nil {
		return model.RuntimeStatus{}, err
	}

	if data == nil {
		result.Logs = "Installer output is not available yet."
		return result, nil
	}

	result.Logs = string(data)

	return result, nil
}

func (m *Manager) sendCommand(ctx context.Context, id, content string) error {
	if content == "" || len(content) > 4096 || strings.ContainsAny(content, "\r\n\x00") {
		return errors.New("console command must be a single line of at most 4096 bytes")
	}

	state, err := m.inspect(ctx, id)
	if err != nil {
		return err
	}

	if state != "running" {
		return errors.New("server is not running")
	}

	input, ok := m.hostProvider().(interface {
		Input(context.Context, string, string) error
	})
	if !ok {
		return errors.New("console input is unavailable")
	}

	return input.Input(ctx, container(id), content)
}
