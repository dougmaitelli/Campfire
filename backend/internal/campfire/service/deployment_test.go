package service

import (
	"context"
	"errors"
	"testing"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

type deploymentReads struct {
	ServerStore
	loads              int
	afterLoad          func()
	cancelAfterRecheck context.CancelFunc
}

func (s *deploymentReads) Get(ctx context.Context, id string) (model.Server, error) {
	s.loads++

	server, err := s.ServerStore.Get(ctx, id)
	if err == nil && s.loads == 1 && s.afterLoad != nil {
		s.afterLoad()
	}

	return server, err
}

func (s *deploymentReads) GuardMutation(ctx context.Context, id string) error {
	err := s.ServerStore.GuardMutation(ctx, id)
	if err == nil && s.loads > 0 && s.cancelAfterRecheck != nil {
		s.cancelAfterRecheck()
	}

	return err
}

func TestBackgroundDeliveryLoadsUnchangedServerOnce(t *testing.T) {
	f := newTransferFixture(t)
	d, ctx, id := f.service.Lifecycle, t.Context(), f.server.ID
	reads := &deploymentReads{ServerStore: d.Servers.store}
	d.Servers.store = reads
	router := &stagedConfigurationRouter{transferRouter: f.router}
	d.configuration = router

	// Installation already delivered and acknowledged this revision.
	if err := d.syncChanged(ctx, id); err != nil {
		t.Fatal(err)
	}

	if reads.loads != 1 || router.deliveries != 0 {
		t.Fatalf("unchanged reconciliation: %d full server loads, %d sends; want 1 load, 0 sends", reads.loads, router.deliveries)
	}

	if receipt, err := d.Sync(ctx, id); err != nil || receipt.Revision != f.server.EmberHash || router.deliveries != 1 {
		t.Fatal("manual delivery must resend the unchanged configuration", receipt, err, router.deliveries)
	}
}

func TestBackgroundDeliveryRechecksDurableJobs(t *testing.T) {
	f := newTransferFixture(t)
	ctx, id := t.Context(), f.server.ID
	other := f.service.Lifecycle
	// Use separate lifecycle locks over the same database, as on two Panels.
	reads := &deploymentReads{ServerStore: other.Servers.store, afterLoad: func() {
		if _, err := f.service.Begin(ctx, id, "target", f.ports); err != nil {
			t.Fatal(err)
		}
	}}
	router := &stagedConfigurationRouter{transferRouter: f.router}
	d := NewServerLifecycleService(NewServerService(reads, other.Embers), other.Sparks, other.Embers, router)

	if err := d.syncChanged(ctx, id); !errors.Is(err, repository.ErrJobActive) {
		t.Fatal("missed transfer reserved during the server read", err)
	}

	if err := d.syncChanged(ctx, id); err != nil {
		t.Fatal("background delivery did not skip an existing job", err)
	}

	if _, err := d.Sync(ctx, id); !errors.Is(err, repository.ErrJobActive) {
		t.Fatal("manual delivery did not report the active job", err)
	}

	if reads.loads != 1 || router.deliveries != 0 {
		t.Fatal("active job allowed additional reads or delivery", reads.loads, router.deliveries)
	}
}

func TestBackgroundDeliveryCancellationAfterRecheck(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Lifecycle

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d.Servers.store = &deploymentReads{ServerStore: d.Servers.store, cancelAfterRecheck: cancel}
	router := &stagedConfigurationRouter{transferRouter: f.router}
	d.configuration = router
	d.forgetDelivery(f.server.ID)

	if err := d.syncChanged(ctx, f.server.ID); !errors.Is(err, context.Canceled) || router.deliveries != 0 {
		t.Fatal("cancelled delivery", err, router.deliveries)
	}
}
