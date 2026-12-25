package service

import (
	"context"
	"errors"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

type transferAdmissionRouter struct {
	*transferRouter
	afterStatus func()
}

func (r *transferAdmissionRouter) Action(ctx context.Context, id string, request model.RuntimeRequest) (model.RuntimeStatus, error) {
	status, err := r.transferRouter.Action(ctx, id, request)
	if err == nil && request.Action == model.ServerActionStatus {
		r.afterStatus()
	}

	return status, err
}

func TestTransferRejectsEmberChangedDuringAdmission(t *testing.T) {
	f := newTransferFixture(t)
	ctx := t.Context()
	d := f.service.Lifecycle

	ember, err := d.Embers.Get(ctx, f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	// A writer in another Panel process does not share the local definition lock.
	d.actions = &transferAdmissionRouter{transferRouter: f.router, afterStatus: func() {
		ember.Startup = "sleep 7200"
		if err := ember.Validate(); err != nil {
			t.Fatal(err)
		}

		if err := repository.NewEmberRepository(f.db.ORM()).Replace(ctx, ember); err != nil {
			t.Fatal(err)
		}
	}}

	work, err := f.service.Begin(ctx, f.server.ID, "target", f.ports)
	if !errors.Is(err, repository.ErrJobState) || work.Active {
		t.Fatalf("stale transfer: active=%v err=%v", work.Active, err)
	}

	var jobs int64
	if err := f.db.ORM().Model(&database.ServerJob{}).Count(&jobs).Error; err != nil || jobs != 0 {
		t.Fatal("rejected transfer created a job", jobs, err)
	}

	current, err := d.Servers.Get(ctx, f.server.ID)
	if err != nil || current.EmberReviewRequired || !current.DeploymentSyncRequired || current.EmberHash != f.server.EmberHash {
		t.Fatal("expected a compatible edit with the original deployment receipt", err)
	}

	// A fresh preflight may reserve the new definition even before it is delivered.
	d.actions = f.router
	if retry, err := f.service.Begin(ctx, f.server.ID, "target", f.ports); err != nil || !retry.Active {
		t.Fatal("fresh transfer could not reserve the pending deployment", err)
	}
}

func TestTransferAcceptsUnchangedLegacyEmber(t *testing.T) {
	f := newTransferFixture(t)
	ctx := t.Context()
	embers := repository.NewEmberRepository(f.db.ORM())

	ember, err := embers.Get(ctx, f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	// Store schema 1 directly: service imports would upgrade it before writing.
	ember.Schema = 1
	ember.RequiredPorts[0].Primary = false

	if err := embers.Replace(ctx, ember); err != nil {
		t.Fatal(err)
	}

	if job, err := f.service.Begin(ctx, f.server.ID, "target", f.ports); err != nil || !job.Active {
		t.Fatal("transfer rejected an unchanged legacy definition", err)
	}
}
