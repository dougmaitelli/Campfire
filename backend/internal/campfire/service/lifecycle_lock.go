package service

import (
	"context"
	"errors"

	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

type serverEditLock struct {
	release          func()
	resourcesChanged bool
	retained         *model.ReservationSnapshot
}

func (l *serverEditLock) applyReservation(server *model.Server) {
	if l != nil && l.resourcesChanged {
		server.RetainedReservation = l.retained
	}
}

// BeforeEdit allows saved configuration changes without disturbing the running
// process. Reservations already in use must remain held until the server stops.
func (s *DeploymentService) BeforeEdit(ctx context.Context, id string, input model.ServerConfiguration) (*serverEditLock, error) {
	return s.beforeEdit(ctx, id, input, false)
}

// BeforeApplyEmber checks operations and reservations even for definition-only updates.
func (s *DeploymentService) BeforeApplyEmber(ctx context.Context, id string, input model.ServerConfiguration) (*serverEditLock, error) {
	return s.beforeEdit(ctx, id, input, true)
}

func (s *DeploymentService) beforeEdit(ctx context.Context, id string, input model.ServerConfiguration, revision bool) (*serverEditLock, error) {
	release, err := s.lockServer(ctx, id)
	if err != nil {
		return nil, err
	}

	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		release()
		return nil, err
	}

	input, err = s.Servers.preserveHiddenVariables(ctx, server, input)
	if err != nil {
		release()
		return nil, err
	}
	lock := &serverEditLock{release: release}
	// Display metadata never alters the runtime or its reservations.
	if !revision && model.SameRuntimeConfiguration(server.ServerConfiguration, input) {
		return lock, nil
	}

	if err := s.guardServer(ctx, id); err != nil {
		release()
		return nil, err
	}

	status, err := s.runActionUnlocked(ctx, id, model.ServerActionStatus, "")
	if err != nil {
		if !errors.Is(err, ErrDeploymentUnavailable) || ctx.Err() != nil {
			release()
			return nil, err
		}

		status.State = model.RuntimeStateUnknown
	}

	if status.Busy || (status.State != model.RuntimeStateUnknown && status.State != "unavailable" && status.State != model.RuntimeStateRunning && status.State != model.RuntimeStateStopped && status.State != model.RuntimeStateNotInstalled && status.State != model.RuntimeStateDeleted) {
		release()
		return nil, ErrServerActive
	}

	previous, desired := server.ServerConfiguration.Reservation(), input.Reservation()
	if previous.Equal(desired) {
		return lock, nil
	}
	node, err := s.Sparks.Get(ctx, server.SparkID)
	if err != nil {
		release()
		return nil, err
	}
	if configureUpgradeRequired(node) && !previous.Union(desired).Equal(desired) {
		release()
		return nil, validation.Detail(ErrServerActive, "lifecycle.reservation.spark_unavailable")
	}
	lock.resourcesChanged = true
	lock.retained = s.reservationBeforeEdit(server, status)

	return lock, nil
}

func (s *DeploymentService) acknowledged(server model.Server) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !server.EmberReviewRequired && !server.DeploymentSyncRequired && server.EmberHash != "" && s.delivered[server.ID] == server.EmberHash
}

// Preserve the observed generation, not each intermediate drawer save. If the
// observation is ambiguous, keep everything the old runtime might still use.
func (s *DeploymentService) reservationBeforeEdit(server model.Server, status model.RuntimeStatus) *model.ReservationSnapshot {
	previous := server.ServerConfiguration.Reservation()
	held := server.RetainedReservation
	r := previous
	if held != nil {
		r = r.Union(held.ResourceReservation)
	}
	disk := r.DiskMB
	var revision string
	if status.ServerID == server.ID {
		switch status.State {
		case model.RuntimeStateDeleted:
			r = model.ResourceReservation{}
			disk = 0
		case model.RuntimeStateStopped:
			r = model.ResourceReservation{}
		case model.RuntimeStateNotInstalled:
			if status.ContainerAbsent {
				r = model.ResourceReservation{}
			}
		case model.RuntimeStateRunning:
			revision = status.ActiveRevision
			if !status.RestartRequired && s.acknowledged(server) {
				r = previous
			} else if held != nil && revision != "" && revision == held.Revision {
				r = held.ResourceReservation
			}
		}
		// A file write can reapply the last *delivered* quota between this
		// save and the next delivery. A live verification alone cannot lower
		// that bound. Keep the previous desired limit if it may be on Spark.
		if verified := status.VerifiedDiskMB; verified != nil && *verified >= 0 && *verified <= disk && s.acknowledged(server) {
			disk = max(previous.DiskMB, *verified)
		}
	}
	r.DiskMB = disk
	// Even an empty snapshot marks this edit as awaiting delivery. A fallback
	// local start must not reuse bindings that admission has already released.
	return &model.ReservationSnapshot{ResourceReservation: r, Revision: revision}
}

func (s *DeploymentService) reconcileReservation(ctx context.Context, server model.Server, status model.RuntimeStatus) error {
	if status.ServerID != server.ID || status.Busy || !s.acknowledged(server) {
		return nil
	}
	remaining := *server.RetainedReservation
	switch status.State {
	case model.RuntimeStateRunning:
		if !status.RestartRequired {
			remaining = model.ReservationSnapshot{ResourceReservation: model.ResourceReservation{DiskMB: remaining.DiskMB}}
		}
	case model.RuntimeStateNotInstalled:
		if !status.ContainerAbsent {
			return nil
		}
		fallthrough
	case model.RuntimeStateStopped:
		remaining = model.ReservationSnapshot{ResourceReservation: model.ResourceReservation{DiskMB: remaining.DiskMB}}
	case model.RuntimeStateDeleted:
		remaining = model.ReservationSnapshot{}
	default:
		return nil
	}
	// Stopping does not shrink the volume. Only release a disk floor higher
	// than the desired allocation when the quota provider verifies the change.
	quotaApplied := server.DiskMB > 0 && status.DiskQuotaEnforced // older Spark
	if verified := status.VerifiedDiskMB; verified != nil && *verified >= 0 {
		// Now the desired deployment is acknowledged. No subsequent file
		// write can apply a superseded quota, so only the live bound remains.
		remaining.DiskMB = min(remaining.DiskMB, *verified)
		quotaApplied = *verified == server.DiskMB
	}
	if remaining.DiskMB <= server.DiskMB || quotaApplied {
		remaining.DiskMB = 0
	}
	var next *model.ReservationSnapshot
	if !remaining.ResourceReservation.Equal(model.ResourceReservation{}) {
		next = &remaining
	}
	if next != nil && next.Revision == server.RetainedReservation.Revision && next.ResourceReservation.Equal(server.RetainedReservation.ResourceReservation) {
		return nil
	}
	return s.Servers.store.UpdateRetainedReservation(ctx, server, next)
}

func (s *DeploymentService) lockServer(ctx context.Context, id string) (func(), error) {
	s.mu.Lock()
	if s.locks == nil {
		s.locks = make(map[string]*deliveryLock)
	}

	lock := s.locks[id]
	if lock == nil {
		lock = &deliveryLock{gate: make(chan struct{}, 1)}
		s.locks[id] = lock
	}

	lock.users++
	s.mu.Unlock()

	drop := func() {
		s.mu.Lock()

		lock.users--
		if lock.users == 0 {
			delete(s.locks, id)
		}
		s.mu.Unlock()
	}

	select {
	case lock.gate <- struct{}{}:
		return func() { <-lock.gate; drop() }, nil
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}
