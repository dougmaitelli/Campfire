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

type mismatchedReceipt struct {
	ConfigurationDispatcher
	spark       string
	wrongServer bool
}

func (r mismatchedReceipt) Deploy(ctx context.Context, spark string, input model.Deployment) (model.ConfigurationReceipt, error) {
	receipt, err := r.ConfigurationDispatcher.Deploy(ctx, spark, input)
	if err == nil && spark == r.spark {
		if r.wrongServer {
			receipt.ServerID = "another-server"
		} else {
			receipt.Revision = model.DeploymentHash(model.Deployment{})
		}
	}

	return receipt, err
}

func TestDeploymentRejectsMismatchedReceipts(t *testing.T) {
	f := newTransferFixture(t)
	d, ctx, id := f.service.Lifecycle, t.Context(), f.server.ID

	for _, wrongServer := range []bool{true, false} {
		d.configuration = mismatchedReceipt{f.router, "source", wrongServer}
		if _, err := d.Sync(ctx, id); !errors.Is(err, ErrDeploymentUnavailable) {
			t.Fatal("accepted invalid source receipt", err)
		}

		if _, cached := d.delivered[id]; cached {
			t.Fatal("invalid delivery left a reusable revision")
		}
	}

	d.configuration = f.router

	transfer, err := f.service.Begin(ctx, id, "target", f.ports)
	if err != nil {
		t.Fatal(err)
	}

	jobs := f.service.Store.Jobs()
	claimJob(t, jobs, transfer.ID)

	job, err := jobs.Get(ctx, transfer.ID)
	if err != nil {
		t.Fatal(err)
	}

	handler := f.service.JobHandler()
	for _, wrongServer := range []bool{true, false} {
		d.configuration = mismatchedReceipt{f.router, "target", wrongServer}

		if _, err := handler.Step(ctx, job); !errors.Is(err, ErrDeploymentUnavailable) {
			t.Fatal("accepted invalid target receipt", err)
		}

		current, err := jobs.Get(ctx, transfer.ID)
		if err != nil || current.Step != model.JobPreparing || current.Data != job.Data {
			t.Fatal("invalid target receipt changed transfer checkpoint", current.Step, err)
		}
	}

	d.configuration = f.router

	if _, err := handler.Step(ctx, job); err != nil {
		t.Fatal(err)
	}

	current, err := jobs.Get(ctx, transfer.ID)
	if err != nil || current.Step != model.JobExporting {
		t.Fatal("valid target receipt did not advance transfer", current.Step, err)
	}

	data, err := current.TransferData()
	if err != nil || data.TargetRevision == "" || data.TargetRevision == f.server.EmberHash {
		t.Fatal("expected a distinct staged revision", err)
	}

	server, err := d.Servers.Get(ctx, id)
	if err != nil || server.SparkID != "source" || server.EmberHash != f.server.EmberHash || d.delivered[id] != f.server.EmberHash {
		t.Fatal("target replaced the authoritative source before placement commit", err)
	}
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
