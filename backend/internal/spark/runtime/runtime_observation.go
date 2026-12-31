package runtime

import (
	"context"
	"errors"
	"os"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

// ConfirmServerAbsent is a read-only check when no saved configuration can
// establish ownership. Never remove orphaned files or containers by name alone.
func (m *Manager) ConfirmServerAbsent(ctx context.Context, id string) error {
	if !utils.IsValidResourceID(id) {
		return errors.New("invalid server identity")
	}

	if _, err := os.Lstat(m.root(id)); err == nil {
		return errors.New("server directory remains without saved configuration; operator recovery required")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	found, err := m.containers().HasServerContainers(ctx, id)
	if err != nil {
		return err
	}

	if found {
		return errors.New("server container remains without saved configuration; operator recovery required")
	}

	return nil
}

func (m *Manager) inspect(ctx context.Context, id string) (string, error) {
	state, err := m.containers().ContainerStatus(ctx, container(id))
	if errors.Is(err, ErrContainerNotFound) {
		return "missing", nil
	}

	return state, err
}

// Polling and completion handle log snapshots and quota failures separately.
func applyObservation(dst *model.RuntimeStatus, status model.RuntimeStatus) {
	dst.State, dst.Ready = status.State, status.Ready
	dst.ContainerAbsent = status.ContainerAbsent
	dst.ActiveRevision, dst.VerifiedDiskMB = status.ActiveRevision, status.VerifiedDiskMB
	dst.RunningResources = status.RunningResources
	dst.RestartRequired = status.RestartRequired
	dst.DiskQuotaEnforced = status.DiskQuotaEnforced
}

// Older entries may only have the revision. The saved deployment is a valid
// source of limits only if it describes that exact container.
func activeContainerResources(active *model.RunningResources, revision string, d *model.Deployment) *model.RunningResources {
	if active == nil && revision != "" && revision == model.ContainerRevision(*d) {
		return d.Configuration.RunningResources()
	}

	return active
}

func (m *Manager) observe(ctx context.Context, d model.Deployment, e *entry) (model.RuntimeStatus, error) {
	observation, ready, monitored := m.logSnapshot(d.ServerID)

	var state string

	var err error

	if monitored {
		var source ProcessState

		source, err = observeProcess(ctx, m.containers(), container(d.ServerID))

		state = source.Status
		if execution := source.executionID(); execution != observation.Executions[model.LogRuntime] {
			ready = false

			if execution != "" {
				observation.Executions[model.LogRuntime] = execution
			}

			m.wakeLogMonitor(d.ServerID)
		}
	} else {
		state, err = m.inspect(ctx, d.ServerID)
	}

	if err != nil {
		return model.RuntimeStatus{}, err
	}

	status := model.RuntimeStatus{ServerID: d.ServerID, State: model.RuntimeState(state)}

	status.LogObservation = observation
	if d.Configuration.DiskMB > 0 && m.Quota == nil {
		status.DiskQuotaError = m.quotaUnavailable
		if status.DiskQuotaError != "" {
			status.DiskQuotaErrorCode = model.RuntimeQuotaUnavailable
		}
	}

	if volume, err := m.volume(d.ServerID); err == nil && m.Quota != nil {
		if err := m.Quota.Verify(ctx, volume, d.Configuration.DiskMB); err == nil {
			status.VerifiedDiskMB = &d.Configuration.DiskMB
			if old := e.LastVerifiedQuotaMB; old == nil || *old != d.Configuration.DiskMB {
				e.LastVerifiedQuotaMB = status.VerifiedDiskMB
				if err := m.persist(d.ServerID, e); err != nil {
					e.LastVerifiedQuotaMB = old
					return model.RuntimeStatus{}, err
				}
			}

			status.DiskQuotaEnforced = d.Configuration.DiskMB > 0
		} else {
			if d.Configuration.DiskMB > 0 {
				status.DiskQuotaError, status.DiskQuotaErrorCode = err.Error(), model.RuntimeQuotaUnavailable
			}
			// A staged limit can differ from the live volume. Reverify the
			// prior observation rather than reporting the staged size as applied.
			if old := e.LastVerifiedQuotaMB; old != nil && *old != d.Configuration.DiskMB && m.Quota.Verify(ctx, volume, *old) == nil {
				status.VerifiedDiskMB = old
			}
		}
	}

	if m.Quota == nil && e.AccountedDiskMB != nil && *e.AccountedDiskMB == d.Configuration.DiskMB && e.Revision == model.ContainerRevision(d) {
		status.VerifiedDiskMB = e.AccountedDiskMB
	}

	if state == "missing" {
		status.ContainerAbsent = true

		status.State = model.RuntimeStateNotInstalled
		if e.Installed {
			status.State = model.RuntimeStateStopped
		}

		if e.Status.State == model.RuntimeStateDeleted {
			status.State = model.RuntimeStateDeleted
		}
	}

	if stoppedContainer(state) {
		status.State = model.RuntimeStateStopped
	}

	if state == "running" {
		if e.Revision == "" {
			// Adopt the previously saved configuration for containers created
			// before revision tracking existed, before staging a replacement.
			e.Revision = model.ContainerRevision(d)
			if err := m.persist(d.ServerID, e); err != nil {
				return model.RuntimeStatus{}, err
			}
		}

		if active := activeContainerResources(e.RunningResources, e.Revision, &d); active != nil {
			observed := *active

			observed.DiskMB = status.VerifiedDiskMB
			if m.Quota == nil {
				observed.DiskMB = e.AccountedDiskMB
			}

			status.RunningResources = &observed
		}

		status.ActiveRevision = e.Revision
		status.RestartRequired = e.Revision != model.ContainerRevision(d)
		status.Ready = (d.Ember.Ready == "" && d.Ember.Readiness == nil) || ready
	}

	return status, nil
}
