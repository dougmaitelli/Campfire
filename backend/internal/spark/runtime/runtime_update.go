package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"campfire/internal/shared/model"
)

type runtimeUpdatePhase string

const (
	runtimePrepared  runtimeUpdatePhase = "prepared"
	runtimeReplacing runtimeUpdatePhase = "replacing"
)

func (e *entry) cancelingRuntimeUpdate() bool {
	return e.PendingRuntimeUpdate != nil && (e.Status.Operation == model.ServerActionStop || e.Status.Operation == model.ServerActionKill)
}

// Only a running game needs a journal. Until commit, the server selection is
// the rollback image. A pull alone never authorizes a stop on recovery.
type runtimeUpdate struct {
	Phase          runtimeUpdatePhase `json:"phase"`
	ImageID        string             `json:"image_id"`
	Ref            string             `json:"ref"`
	PreviousPolicy string             `json:"previous_policy"`
	Revision       string             `json:"revision"`
}

func runtimeUpdateProgress(result model.RuntimeUpdateResult) string {
	switch result {
	case model.RuntimeUpdateUnchanged:
		return "Already up to date"
	case model.RuntimeUpdateUpdated:
		return "Runtime image updated"
	case model.RuntimeUpdateRolledBack:
		return "Previous runtime restored"
	case model.RuntimeUpdateRollbackFailed:
		return "Runtime rollback failed"
	}

	return ""
}

// Stage the selection until the operation result and journal can be committed
// together. In particular, a stopped server has no container to recover from.
type runtimeOutcome struct {
	result  model.RuntimeUpdateResult
	ref, id string
}

var errRuntimeUnconfirmed = errors.New("runtime image recovery pending; check Docker and Spark storage, then restart Spark to retry or stop the server to cancel recovery")

func (m *Manager) updateRuntime(ctx context.Context, d model.Deployment, e *entry) (runtimeOutcome, error) {
	e.mu.Lock()
	pending, old, running := e.PendingRuntimeUpdate, e.RuntimeImageID, e.Status.State == model.RuntimeStateRunning
	e.mu.Unlock()

	if pending != nil {
		return m.reconcileRuntimeUpdate(ctx, d, e, pending, errors.New("runtime update interrupted by Spark restart"))
	}

	ref := d.Configuration.Image
	m.progress(d.ServerID, e, "Pulling runtime image")

	id, err := m.fetchRuntimeImage(ctx, ref, e, true)
	if err != nil {
		return runtimeOutcome{}, err
	}

	state, err := m.inspect(ctx, d.ServerID)
	if err != nil {
		return runtimeOutcome{}, err
	}

	if running && state != "running" || !running && state != "exited" && state != "created" && state != "missing" {
		return runtimeOutcome{}, errors.New("server power state changed during runtime pull; retry the update")
	}

	if running {
		old, err = m.containers().ContainerImageID(ctx, container(d.ServerID))
		if err != nil {
			return runtimeOutcome{}, err
		}

		if !dockerImageID.MatchString(old) {
			return runtimeOutcome{}, errors.New("could not identify current game image")
		}
	}
	// Different index IDs do not prove that the host's image changed. A
	// stopped server can still repair a missing local selection with a pull.
	same := id == old
	if !same && old != "" {
		same, err = m.samePlatformImage(ctx, old, id)
		if err != nil && running {
			return runtimeOutcome{}, fmt.Errorf("compare runtime images before stopping: %w", err)
		}
	}

	if same {
		if running {
			id = old
		}

		return runtimeOutcome{model.RuntimeUpdateUnchanged, ref, id}, nil
	}

	if !running {
		return runtimeOutcome{model.RuntimeUpdateUpdated, ref, id}, nil
	}

	if err := m.preflightRuntimeUpdate(ctx, d); err != nil {
		return runtimeOutcome{}, err
	}

	signal, err := model.StopSignal(d.Ember.Stop)
	if err != nil {
		return runtimeOutcome{}, err
	}

	target, policy, err := m.containers().RestartPolicy(ctx, container(d.ServerID))
	if err != nil {
		return runtimeOutcome{}, err
	}

	pending = &runtimeUpdate{Phase: runtimePrepared, ImageID: id, Ref: ref, PreviousPolicy: policy, Revision: model.ContainerRevision(d)}

	e.mu.Lock()

	previousRef := e.RuntimeImageRef
	if previousRef == "" {
		previousRef = ref
	}

	err = m.persistImageState(d.ServerID, e, previousRef, old, pending)
	e.mu.Unlock()

	if err != nil {
		return runtimeOutcome{}, err
	}

	m.progress(d.ServerID, e, "Stopping game for runtime update")
	// Unlike a manual stop, an already-exited game is not success. Check
	// the original container after all preflight work and the journal write.
	state, err = m.containers().ContainerStatus(ctx, target)
	if err != nil {
		return runtimeOutcome{}, err
	}

	if state != "running" {
		return runtimeOutcome{}, errors.New("server power state changed during runtime preflight; retry the update")
	}

	if err = m.stopActive(ctx, d, state, signal); err == nil {
		// An inactive container alone is not proof Spark stopped it. Only
		// authorize a recovery start once our stop has completed.
		e.mu.Lock()
		pending.Phase = runtimeReplacing
		err = m.persist(d.ServerID, e)
		e.mu.Unlock()

		if err == nil {
			err = m.startImage(ctx, d, e, id)
		}
	}

	return m.reconcileRuntimeUpdate(ctx, d, e, pending, err)
}

func (m *Manager) preflightRuntimeUpdate(ctx context.Context, d model.Deployment) error {
	if _, err := model.Startup(d.Ember.Startup, environment(d)); err != nil {
		return err
	}

	if _, err := os.Lstat(filepath.Join(m.root(d.ServerID), "restore-previous")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("previous restore data requires operator recovery before updating")
	}

	if _, err := m.seccompPath(); err != nil {
		return err
	}

	volume, err := m.volume(d.ServerID)
	if err != nil {
		return err
	}

	if err := m.checkDiskAllocationWithScan(ctx, volume, d.Configuration.DiskMB, liveDiskCheck); err != nil {
		return err
	}

	return validateConfiguration(volume, d)
}

// A valid ID means running, an empty ID means confirmed inactive. Neither
// Docker errors nor transitional states authorize a destructive rollback.
func (m *Manager) confirmRuntime(ctx context.Context, server string, e *entry) (string, error) {
	for attempt := range 5 {
		if attempt > 0 {
			m.progress(server, e, "Waiting for Docker to confirm runtime image")

			select {
			case <-ctx.Done():
				return "", errRuntimeUnconfirmed
			case <-time.After(time.Second << (attempt - 1)):
			}
		}

		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		state, err := m.inspect(probe, server)

		var actual string
		if err == nil && state == "running" {
			actual, err = m.containers().ContainerImageID(probe, container(server))
		}

		cancel()

		if err != nil {
			continue
		}

		switch state {
		case "running":
			if dockerImageID.MatchString(actual) {
				return actual, nil
			}
		case "missing", "exited", "created", "dead":
			return "", nil
		}
	}

	return "", errRuntimeUnconfirmed
}

func (m *Manager) reconcileRuntimeUpdate(ctx context.Context, d model.Deployment, e *entry, pending *runtimeUpdate, cause error) (runtimeOutcome, error) {
	actual, err := m.confirmRuntime(ctx, d.ServerID, e)
	if err != nil {
		return runtimeOutcome{}, err
	}

	if pending.Phase != runtimeReplacing && actual == "" {
		// Shutdown was never confirmed. Leave an independent exit alone.
		return runtimeOutcome{}, cause
	}

	if actual == pending.ImageID {
		// Docker may have started the replacement before Spark saved its revision.
		e.mu.Lock()
		e.Revision = pending.Revision

		e.RunningResources = nil
		if pending.Revision == model.ContainerRevision(d) {
			e.RunningResources = d.Configuration.RunningResources()
		}
		e.mu.Unlock()

		return runtimeOutcome{model.RuntimeUpdateUpdated, pending.Ref, pending.ImageID}, nil
	}

	if actual != "" && actual != e.RuntimeImageID {
		return runtimeOutcome{}, fmt.Errorf("unexpected running game image: %w", errRuntimeUnconfirmed)
	}

	if cause == nil {
		cause = errors.New("game did not stay running with the new runtime image")
	}

	result, err := m.rollbackRuntime(d, e, pending, cause)

	return runtimeOutcome{result: result}, err
}

func (m *Manager) rollbackRuntime(d model.Deployment, e *entry, pending *runtimeUpdate, cause error) (model.RuntimeUpdateResult, error) {
	if m.ctx.Err() != nil {
		return "", cause // Leave the journal for the next Spark process.
	}

	m.progress(d.ServerID, e, "Restoring previous runtime image")

	recovery, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
	defer cancel()

	e.mu.Lock()
	old := e.RuntimeImageID
	d.Configuration.Image = e.RuntimeImageRef
	e.mu.Unlock()

	err := m.restorePreviousRuntime(recovery, d, e, old, pending)
	if errors.Is(err, errRuntimeUnconfirmed) {
		return "", err
	}

	if err != nil {
		return model.RuntimeUpdateRollbackFailed, errors.Join(cause, fmt.Errorf("restore previous runtime: %w", err))
	}

	return model.RuntimeUpdateRolledBack, cause
}

func (m *Manager) restorePreviousRuntime(ctx context.Context, d model.Deployment, e *entry, old string, pending *runtimeUpdate) error {
	current, err := m.confirmRuntime(ctx, d.ServerID, e)
	if err != nil {
		return err
	}

	if current != "" {
		if current != old {
			return errRuntimeUnconfirmed
		}
		// A crash between disabling restarts and stopping must not leave
		// the original game running with the wrong restart policy.
		target, policy, err := m.containers().RestartPolicy(ctx, container(d.ServerID))
		if err != nil {
			return err
		}

		if policy != pending.PreviousPolicy {
			return m.containers().SetRestartPolicy(ctx, target, pending.PreviousPolicy)
		}

		return nil
	}

	if pending.Phase != runtimeReplacing {
		return errors.New("original game exited before shutdown was confirmed")
	}

	if err := m.startImage(ctx, d, e, old); err != nil {
		return err
	}

	current, err = m.confirmRuntime(ctx, d.ServerID, e)
	if err != nil {
		return err
	}

	if current != old {
		return errors.New("game did not stay running with the previous runtime image")
	}

	return nil
}
