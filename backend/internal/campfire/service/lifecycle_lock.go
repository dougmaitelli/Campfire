package service

import (
	"context"
	"errors"
	"net/netip"

	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

// BeforeEdit allows saved configuration changes without disturbing the running
// process. Reservations already in use must remain held until the server stops.
func (s *DeploymentService) BeforeEdit(ctx context.Context, id string, input model.ServerConfiguration) (func(), error) {
	return s.beforeEdit(ctx, id, input, false)
}

// BeforeApplyEmber checks operations and reservations even for definition-only updates.
func (s *DeploymentService) BeforeApplyEmber(ctx context.Context, id string, input model.ServerConfiguration) (func(), error) {
	return s.beforeEdit(ctx, id, input, true)
}

func (s *DeploymentService) beforeEdit(ctx context.Context, id string, input model.ServerConfiguration, revision bool) (func(), error) {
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
	// Display metadata never alters the runtime or its reservations.
	if !revision && model.SameRuntimeConfiguration(server.ServerConfiguration, input) {
		return release, nil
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

	if reservationErr := checkRetainedReservations(server, input); reservationErr != nil {
		if status.State == model.RuntimeStateRunning || status.State == model.RuntimeStateUnknown || status.State == "unavailable" {
			release()
			return nil, reservationErr
		}

		node, err := s.Sparks.Get(ctx, server.SparkID)
		if err != nil {
			release()
			return nil, err
		}

		if !node.Connected || configureUpgradeRequired(node) {
			release()
			return nil, validation.Detail(ErrServerActive, "connect and update the Spark before releasing server reservations")
		}
	}

	return release, nil
}

func checkRetainedReservations(server model.Server, input model.ServerConfiguration) error {
	if input.CPULimit < server.CPULimit || input.MemoryMB < server.MemoryMB || input.DiskMB < server.DiskMB {
		return validation.Detail(ErrServerActive, "stop the server before reducing resource reservations")
	}

	for _, used := range server.Ports {
		found := false

		for _, port := range input.Ports {
			oldIP, oldErr := netip.ParseAddr(used.BindIP)

			newIP, newErr := netip.ParseAddr(port.BindIP)
			if oldErr == nil && newErr == nil && oldIP.Unmap() == newIP.Unmap() && used.HostPort == port.HostPort && used.Protocol == port.Protocol {
				found = true
				break
			}
		}

		if !found {
			return validation.Detail(ErrServerActive, "stop the server before removing or replacing reserved host ports")
		}
	}

	return nil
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
