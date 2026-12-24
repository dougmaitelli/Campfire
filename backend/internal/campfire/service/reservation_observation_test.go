package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

func waitIdleReservationStatus(t *testing.T, d *ServerLifecycleService, id string) model.RuntimeStatus {
	t.Helper()

	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		s, err := d.Action(t.Context(), id, model.ServerActionStatus)
		if err != nil {
			t.Fatal(err)
		}

		if !s.Busy {
			return s
		}

		time.Sleep(5 * time.Millisecond)
	}

	t.Fatal("runtime remained busy")

	return model.RuntimeStatus{}
}

func TestMissingDeploymentCannotReleaseLiveBindings(t *testing.T) {
	f := newTransferFixture(t)
	ctx := t.Context()

	d := f.service.Lifecycle
	if _, err := d.Action(ctx, f.server.ID, model.ServerActionStart); err != nil {
		t.Fatal(err)
	}

	if s := waitIdleReservationStatus(t, d, f.server.ID); s.State != model.RuntimeStateRunning {
		t.Fatal(s)
	}

	previous := f.server.ServerConfiguration
	if err := os.Remove(filepath.Join(f.router.stores[previous.SparkID].Directory, previous.SparkID, f.server.ID+".json")); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Action(ctx, f.server.ID, model.ServerActionStatus); err == nil {
		t.Fatal("lost configuration reported as an absent server")
	}

	next := previous
	next.MemoryMB = 64

	next.Ports = append([]model.ServerPort(nil), previous.Ports...)
	next.Ports[0].HostPort++

	saved, err := d.Servers.Update(ctx, f.server.ID, next)
	if err != nil || saved.RetainedReservation == nil {
		t.Fatal(saved, err)
	}

	probe := previous
	probe.Name = "conflicting game"

	probe.MemoryMB = 64
	if _, err = d.Servers.Create(ctx, probe); !errors.Is(err, ErrServerConflict) {
		t.Fatal("orphaned container resources released", err)
	}
}

func TestAccountingOnlyStartConfirmsLowerDiskReservation(t *testing.T) {
	f := newTransferFixture(t)
	ctx := t.Context()
	d := f.service.Lifecycle

	f.source.Quota = nil
	for _, mb := range []int64{16, 8, 0} {
		next := f.server.ServerConfiguration

		next.DiskMB = mb
		if _, err := d.Servers.Update(ctx, f.server.ID, next); err != nil {
			t.Fatal(err)
		}

		if err := d.syncChanged(ctx, f.server.ID); err != nil {
			t.Fatal(err)
		}

		if _, err := d.Action(ctx, f.server.ID, model.ServerActionRestart); err != nil {
			t.Fatal(err)
		}

		s := waitIdleReservationStatus(t, d, f.server.ID)
		if s.State != model.RuntimeStateRunning || s.DiskQuotaEnforced || s.VerifiedDiskMB == nil || *s.VerifiedDiskMB != mb {
			t.Fatalf("expected accounting-only confirmation of %d: %+v", mb, s)
		}

		saved, err := d.Servers.Get(ctx, f.server.ID)
		if err != nil || saved.RetainedReservation != nil {
			t.Fatal("accounting-only startup left reservation", saved, err)
		}
	}
}

func TestOlderSparkExplainsUnconfirmedZeroDiskLimit(t *testing.T) {
	f := newTransferFixture(t)
	ctx := t.Context()
	d := f.service.Lifecycle
	r := &activityRuntime{status: model.RuntimeStatus{ServerID: f.server.ID, State: model.RuntimeStateRunning}}
	d.configuration, d.actions = r, r
	next := f.server.ServerConfiguration

	next.DiskMB = 0
	if _, err := d.Servers.Update(ctx, f.server.ID, next); err != nil {
		t.Fatal(err)
	}

	if err := d.syncChanged(ctx, f.server.ID); err != nil {
		t.Fatal(err)
	}

	s, err := d.Action(ctx, f.server.ID, model.ServerActionStatus)
	if err != nil || s.DiskQuotaErrorCode != model.RuntimeQuotaUnavailable || s.DiskQuotaError == "" {
		t.Fatal("no explanation for retained legacy allocation", s, err)
	}

	saved, err := d.Servers.Get(ctx, f.server.ID)
	if err != nil || saved.RetainedReservation == nil || saved.RetainedReservation.DiskMB != f.server.DiskMB {
		t.Fatal("unverified disk allocation released", saved, err)
	}
}

type pausedCleanupRouter struct {
	*transferRouter
	entered, proceed chan struct{}
}

func (r *pausedCleanupRouter) Job(ctx context.Context, node string, q model.JobRequest) (model.JobResult, error) {
	if node == "source" && q.Operation == model.JobOperationCleanup {
		select {
		case <-r.entered:
		default:
			close(r.entered)
		}

		select {
		case <-r.proceed:
		case <-ctx.Done():
			return model.JobResult{}, ctx.Err()
		}
	}

	return r.transferRouter.Job(ctx, node, q)
}
func TestTransferAllocationsAcrossCutover(t *testing.T) {
	f := newTransferFixture(t)
	ctx := t.Context()
	d := f.service.Lifecycle
	q := &reservationQuota{}
	q.limit.Store(16)

	f.source.Quota = q
	if err := f.db.ORM().Exec("UPDATE sparks SET memory_mb=256, disk_mb=16 WHERE id=?", f.server.SparkID).Error; err != nil {
		t.Fatal(err)
	}

	next := f.server.ServerConfiguration

	next.DiskMB = 8
	if _, err := d.Servers.Update(ctx, f.server.ID, next); err != nil {
		t.Fatal(err)
	}

	item, err := f.service.Begin(ctx, f.server.ID, "target", f.ports)
	if err != nil {
		t.Fatal(err)
	}

	history := repository.NewResourceHistoryRepository(f.db.ORM())
	d.History = &ResourceHistoryService{Store: history, Interval: time.Second}
	check := func(sourceMB int64) {
		t.Helper()

		snap, err := d.Monitoring(ctx, Principal{Admin: true})
		if err != nil {
			t.Fatal(err)
		}

		if len(snap.Sparks) != 2 || len(snap.Servers) != 1 || snap.Allocated.DiskMB != sourceMB+8 {
			t.Fatalf("usage rows %d, allocated %+v", len(snap.Servers), snap.Allocated)
		}

		for _, n := range snap.Sparks {
			if n.ID == "source" && n.Allocated.DiskMB != sourceMB || n.ID == "target" && n.Allocated.DiskMB != 8 {
				t.Fatalf("%s allocation %+v", n.ID, n.Allocated)
			}
		}

		hidden, err := history.MonitoringAllocations(ctx, 999, false, nil)
		if err != nil || len(hidden) != 0 {
			t.Fatal("unauthorized reservation visible", hidden, err)
		}

		probe := next
		probe.Name = "Source disk probe"

		probe.Ports = append([]model.ServerPort(nil), next.Ports...)
		probe.Ports[0].HostPort++

		_, err = d.Servers.Create(ctx, probe)
		if (sourceMB > 0 && !errors.Is(err, ErrServerConflict)) || (sourceMB == 0 && err != nil) {
			t.Fatalf("source allocation %d disagrees with admission: %v", sourceMB, err)
		}
	}
	check(16)

	router := &pausedCleanupRouter{f.router, make(chan struct{}), make(chan struct{})}
	f.service.jobs = router

	startTestRunner(t, transferRunner(f.service))

	select {
	case <-router.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("did not reach source cleanup")
	}

	check(16)
	close(router.proceed)
	waitTransfer(t, f.service, item.ID, model.TransferPhaseComplete)
	check(0)
}
