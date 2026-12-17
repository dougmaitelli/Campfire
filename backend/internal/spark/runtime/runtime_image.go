package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
)

var errImageMigration = errors.New("runtime image selection could not be recovered; check Docker and Spark storage before retrying")

// ImageKey uses Docker's familiar spelling, retaining registry ports, namespaces and
// case-sensitive tags. A digest takes precedence over any accompanying tag.
func ImageKey(ref string) string {
	if dockerImageID.MatchString(ref) {
		return ref
	}

	name, digest, pinned := strings.Cut(ref, "@")
	if pinned {
		if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
			name = name[:colon]
		}
	} else if strings.LastIndexByte(name, ':') <= strings.LastIndexByte(name, '/') {
		name += ":latest"
	}

	first, rest, slash := strings.Cut(name, "/")
	if slash && (first == "docker.io" || first == "index.docker.io") {
		name = rest
		if ns, _, ok := strings.Cut(rest, "/"); ok && (ns == "localhost" || strings.ContainsAny(ns, ".:")) {
			name = "docker.io/" + rest
		}
	}

	if repo, ok := strings.CutPrefix(name, "library/"); ok && !strings.Contains(repo, "/") {
		name = repo
	}

	if pinned {
		return name + "@" + digest
	}

	return name
}

// Docker changes the host-wide tag before pull returns. Keep the lookup and
// pull together, including installer pulls which may use the same tag.
func (m *Manager) lockImage(ctx context.Context, ref string) (func(), error) {
	key := ImageKey(ref)

	for {
		m.mu.Lock()
		for _, unresolved := range m.unresolvedImages {
			if ImageKey(unresolved) == key {
				m.mu.Unlock()
				return nil, errImageMigration
			}
		}

		if m.imageLocks == nil {
			m.imageLocks = make(map[string]chan struct{})
		}

		wait := m.imageLocks[key]
		if wait == nil {
			m.imageLocks[key] = make(chan struct{})
			m.mu.Unlock()

			return func() {
				m.mu.Lock()
				close(m.imageLocks[key])
				delete(m.imageLocks, key)
				m.mu.Unlock()
			}, nil
		}
		m.mu.Unlock()

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait:
		}
	}
}

func (e *entry) selectImage(ref, id string) {
	e.RuntimeImageRef, e.RuntimeImageID = ref, id
	if id != "" && !slices.Contains(e.Images, id) {
		e.Images = append(e.Images, id)
	}
}

// Caller holds e.mu. Roll back only before rename. After rename the new
// selection and journal are visible even if directory synchronization fails.
func (m *Manager) persistImageState(server string, e *entry, ref, id string, pending *runtimeUpdate) error {
	oldRef, oldID, images, journal := e.RuntimeImageRef, e.RuntimeImageID, e.Images, e.PendingRuntimeUpdate
	e.selectImage(ref, id)
	e.PendingRuntimeUpdate = pending

	err := m.persist(server, e)
	if err != nil && !errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		e.RuntimeImageRef, e.RuntimeImageID, e.Images, e.PendingRuntimeUpdate = oldRef, oldID, images, journal
	}

	return err
}

func (m *Manager) cachedImage(ctx context.Context, ref string) (string, error) {
	id, found, err := m.containers().LookupImage(ctx, ref)
	if err != nil {
		return "", fmt.Errorf("inspect runtime image %s: %w", ref, err)
	}

	if !found {
		return "", nil
	}

	if !dockerImageID.MatchString(id) {
		return "", fmt.Errorf("invalid image ID for %s", ref)
	}

	return id, nil
}

func (m *Manager) fetchRuntimeImage(ctx context.Context, ref string, e *entry, refresh bool) (string, error) {
	unlock, err := m.lockImage(ctx, ref)
	if err != nil {
		return "", err
	}
	defer unlock()

	if !refresh {
		if id, err := m.cachedImage(ctx, ref); err != nil || id != "" {
			return id, err
		}
	}

	if err := m.containers().PullImage(ctx, ref, e.hostConsoleWriter()); err != nil {
		return "", fmt.Errorf("pull image %s: %w", ref, err)
	}

	id, err := m.cachedImage(ctx, ref)
	if err == nil && id == "" {
		err = fmt.Errorf("runtime image %s missing after pull", ref)
	}

	if err == nil && !strings.Contains(ref, "@") {
		m.publishImage(ctx, ref, id)
	}

	return id, err
}

// Install, portable restore and transfer publish their selection before the
// new game directory can be marked installed, even after a Spark restart.
func (m *Manager) prepareRuntimeImage(ctx context.Context, d model.Deployment, e *entry, refresh bool) error {
	id, err := m.fetchRuntimeImage(ctx, d.Configuration.Image, e, refresh)
	if err != nil {
		return err
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	return m.persistImageState(d.ServerID, e, d.Configuration.Image, id, nil)
}

// An explicit change to the configured reference selects a different cached
// image. Never fall back to a moved tag for a missing selected ID.
func (m *Manager) launchImage(ctx context.Context, d model.Deployment, e *entry) (string, error) {
	e.mu.Lock()
	ref, id := e.RuntimeImageRef, e.RuntimeImageID
	e.mu.Unlock()

	if ref != d.Configuration.Image && ImageKey(ref) != ImageKey(d.Configuration.Image) {
		var err error

		id, err = m.cachedImage(ctx, d.Configuration.Image)
		if err != nil {
			return "", err
		}
	}

	if !dockerImageID.MatchString(id) {
		return "", errors.New("runtime image unavailable; update the runtime image before starting")
	}

	return id, nil
}

// RestoreRuntimeImage runs for all saved deployments before accepting commands.
// Migrating on first start would lose the old ID if a peer pulled the tag first.
func (m *Manager) RestoreRuntimeImage(d model.Deployment) error {
	e, err := m.loadState(d.ServerID)
	if err != nil {
		m.blockImage(d.ServerID, d.Configuration.Image)
		return err
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.recovered.Store(false)

	if !e.Installed && !e.UpdateIncomplete {
		return nil
	}

	if e.PendingRuntimeUpdate != nil {
		m.maintenance.RLock()

		action := model.ServerActionUpdateRuntime
		if e.cancelingRuntimeUpdate() {
			action = e.Status.Operation
		}

		e.Status.Busy, e.Status.FileSystemBusy = true, action.LocksFileSystem()
		e.Status.Error, e.Status.ErrorCode, e.Status.RuntimeUpdateResult = "", "", ""
		e.Status.Operation, e.Status.OperationState, e.Status.Progress = action, model.OperationRunning, "Recovering runtime update"

		q := model.RuntimeRequest{ServerID: d.ServerID, Action: action, OperationID: e.Status.OperationID}
		if err := m.launchOperation(d, q, e); err != nil {
			m.maintenance.RUnlock()
			return err
		}

		return nil
	}

	if e.RuntimeImageRef != "" {
		return nil
	}

	m.blockImage(d.ServerID, d.Configuration.Image)

	return m.migrateRuntimeImage(d.ServerID, d.Configuration.Image, e)
}

func (m *Manager) blockImage(id, ref string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.unresolvedImages == nil {
		m.unresolvedImages = make(map[string]string)
	}

	m.unresolvedImages[id] = ref
}

func (m *Manager) unresolvedImage(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.unresolvedImages[id]
}

// Keep the original reference fenced across failed inspections and writes.
// Neither a peer pull nor cleanup may destroy evidence needed for a retry.
func (m *Manager) migrateRuntimeImage(server, configured string, e *entry) error {
	if e.PendingRuntimeUpdate != nil {
		return errImageMigration
	}

	if (e.Installed || e.UpdateIncomplete) && e.RuntimeImageRef == "" {
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		defer cancel()

		ref, id, err := m.containers().LegacyContainerImage(ctx, container(server), configured)
		if errors.Is(err, ErrContainerNotFound) {
			ref = configured
			id, err = m.cachedImage(ctx, ref)
		} else if err == nil && (!dockerImageID.MatchString(id) || model.Image(ref) != nil) {
			return errors.New("invalid legacy game container image")
		}

		if err != nil {
			return err
		}

		if err := m.persistImageState(server, e, ref, id, nil); err != nil {
			return err
		}
	} else if e.RuntimeImageRef != "" {
		// A previous migration may have renamed state.json but not synced
		// its directory. Confirm durability before unblocking peer pulls.
		if err := syncBackupDirectory(m.root(server)); err != nil {
			return err
		}
	}

	m.mu.Lock()
	delete(m.unresolvedImages, server)
	m.mu.Unlock()

	return nil
}
