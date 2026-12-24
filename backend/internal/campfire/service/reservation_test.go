package service

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

// Distinguish a quota on the volume from the size in the delivered deployment.
type reservationQuota struct{ limit, used atomic.Int64 }

func (q *reservationQuota) Prepare(_ context.Context, _ string, mb int64) error {
	if mb > 0 && q.used.Load() > mb {
		return errors.New("data exceeds requested allocation")
	}

	q.limit.Store(mb)

	return nil
}
func (q *reservationQuota) Verify(_ context.Context, _ string, mb int64) error {
	if q.limit.Load() != mb {
		return errors.New("quota not applied")
	}

	return nil
}

func TestAllocationSyncWithMatchingDeployment(t *testing.T) {
	for _, scenario := range []string{"reverted", "legacy"} {
		t.Run(scenario, func(t *testing.T) {
			f := newTransferFixture(t)

			ctx, d, id := t.Context(), f.service.Lifecycle, f.server.ID
			if scenario == "legacy" {
				// Snapshots persisted before allocation acknowledgements had no flag.
				if err := f.db.ORM().Exec("UPDATE servers SET retained_reservation = ? WHERE id = ?", `{"disk_mb":32}`, id).Error; err != nil {
					t.Fatal(err)
				}

				d.delivered = nil
			} else {
				next := f.server.ServerConfiguration

				next.MemoryMB /= 2
				if _, err := d.Servers.Update(ctx, id, next); err != nil {
					t.Fatal(err)
				}

				if _, err := d.Servers.Update(ctx, id, f.server.ServerConfiguration); err != nil {
					t.Fatal(err)
				}
			}

			pending, err := d.Servers.Get(ctx, id)
			if err != nil || pending.EmberHash != f.server.EmberHash || !pending.DeploymentSyncRequired || pending.EmberReviewRequired {
				t.Fatal("allocation needs sync despite matching deployment", pending, err)
			}

			if _, err := d.Action(ctx, id, model.ServerActionStart); !errors.Is(err, ErrServerConflict) {
				t.Fatal("started with an unconfirmed allocation", err)
			}

			if err := d.syncChanged(ctx, id); err != nil {
				t.Fatal(err)
			}

			synced, err := d.Servers.Get(ctx, id)
			if err != nil || synced.DeploymentSyncRequired || synced.EmberUpdateAvailable {
				t.Fatal("sync did not clear allocation notice", synced, err)
			}

			if _, err := d.Action(ctx, id, model.ServerActionStart); err != nil || waitIdleReservationStatus(t, d, id).State != model.RuntimeStateRunning {
				t.Fatal("confirmed allocation did not allow start", err)
			}
		})
	}
}

func TestStagedResourceReservations(t *testing.T) {
	f := newTransferFixture(t)
	ctx := t.Context()
	d := f.service.Lifecycle
	q := &reservationQuota{}
	q.used.Store(12)

	f.source.Quota = q
	if err := f.db.ORM().Exec("UPDATE sparks SET cpu_limit=2, memory_mb=256, disk_mb=32 WHERE id=?", f.server.SparkID).Error; err != nil {
		t.Fatal(err)
	}

	action := func(a model.ServerAction) model.RuntimeStatus {
		t.Helper()

		s, err := d.Action(ctx, f.server.ID, a)
		if err != nil {
			t.Fatal(err)
		}

		return s
	}
	wait := func() model.RuntimeStatus {
		t.Helper()

		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			s := action(model.ServerActionStatus)
			if !s.Busy {
				return s
			}

			time.Sleep(5 * time.Millisecond)
		}

		t.Fatal("operation did not finish")

		return model.RuntimeStatus{}
	}

	action(model.ServerActionStart)

	original := wait()
	if original.State != model.RuntimeStateRunning {
		t.Fatal(original)
	}

	old := f.server.ServerConfiguration
	edit := func(cpu float64, mem, disk int64, port int) model.Server {
		t.Helper()

		c := old
		c.CPULimit, c.MemoryMB, c.DiskMB = cpu, mem, disk

		c.Ports = append([]model.ServerPort(nil), old.Ports...)
		c.Ports[0].HostPort = port

		s, err := d.Servers.Update(ctx, f.server.ID, c)
		if err != nil {
			t.Fatal(err)
		}

		return s
	}
	syncSaved := func() {
		t.Helper()

		if err := d.syncChanged(ctx, f.server.ID); err != nil {
			t.Fatal(err)
		}
	}
	a := old.Ports[0].HostPort
	b, c := a+1, a+2
	edit(2, 256, 32, b)
	syncSaved()

	s := wait()
	if !s.RestartRequired || s.OperationID != original.OperationID {
		t.Fatal("save disturbed the running server", s)
	}
	// Reverting to the active generation must clear the edit without restarting.
	edit(old.CPULimit, old.MemoryMB, old.DiskMB, a)
	syncSaved()

	if s := wait(); s.RestartRequired || s.OperationID != original.OperationID {
		t.Fatal("revert disturbed container", s)
	}

	if reverted, err := d.Servers.Get(ctx, f.server.ID); err != nil || reverted.RetainedReservation != nil {
		t.Fatal("reverted edit left a reservation", err)
	}

	edit(2, 256, 32, b)
	syncSaved()
	edit(0.5, 64, 8, c)
	// A file write can still reapply B's delivered quota before C reaches Spark.
	probe := old
	probe.Name = "Disk probe"
	probe.MemoryMB = 64
	probe.CPULimit = 0.5
	probe.DiskMB = 16

	probe.Ports = append([]model.ServerPort(nil), old.Ports...)

	probe.Ports[0].HostPort = b
	if _, err := d.Servers.Create(ctx, probe); !errors.Is(err, ErrServerConflict) || !strings.Contains(err.Error(), "disk capacity") {
		t.Fatalf("released superseded quota before delivery: %v", err)
	}

	if _, err := f.router.stores[old.SparkID].Files(ctx, old.SparkID, model.FileRequest{ServerID: f.server.ID, Operation: model.FileOperationMkdir, Path: "pre-delivery"}); err != nil || q.limit.Load() != 32 {
		t.Fatal("expected file operation to apply locally saved quota", err)
	}

	syncSaved()
	// A panel restart loses delivery cache, not the old reservation. A read-only
	// status before the panel has redelivered cannot release anything.
	d.deliveryMu.Lock()
	d.delivered = nil
	d.deliveryMu.Unlock()
	wait()

	targets, err := repository.NewResourceHistoryRepository(f.db.ORM()).Targets(ctx, 0, true)
	if err != nil || len(targets) != 1 || targets[0].CPULimit != 1 || targets[0].MemoryMB != 128 || targets[0].DiskMB != 32 {
		t.Fatal("dashboard includes intermediate or misses running allocation", targets, err)
	}

	node, err := d.Sparks.Get(ctx, old.SparkID)
	if err != nil {
		t.Fatal(err)
	}

	free, err := d.Servers.store.AvailablePorts(ctx, node, "")
	if err != nil {
		t.Fatal(err)
	}

	available := func(p int) bool {
		for _, v := range free {
			if v.Start <= p && p <= v.End {
				return true
			}
		}

		return false
	}
	if available(a) || !available(b) || available(c) {
		t.Fatal("expected only superseded port B to be free", free)
	}

	competitor := old
	competitor.Name = "Second"
	competitor.CPULimit, competitor.MemoryMB, competitor.DiskMB = 1.5, 192, 24

	_, err = d.Servers.Create(ctx, competitor)
	for _, reason := range []string{"CPU capacity", "memory capacity", "disk capacity", "25565/tcp"} {
		if !errors.Is(err, ErrServerConflict) || !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %s conflict, got %v", reason, err)
		}
	}
	// A rejected revision must not leave a new reservation or alter the saved edit.
	bad := competitor
	bad.Name = old.Name

	bad.CPULimit = 3
	if _, err := d.Servers.Update(ctx, f.server.ID, bad); !errors.Is(err, ErrServerConflict) {
		t.Fatal("over-allocation accepted", err)
	}

	saved, err := d.Servers.Get(ctx, f.server.ID)
	if err != nil || saved.Ports[0].HostPort != c || saved.RetainedReservation == nil {
		t.Fatal("rejected edit changed state", saved, err)
	}
	// Simulate a quota too small for the current data: even a stopped container
	// and a delivery acknowledgement are not evidence the disk was released.
	syncSaved()
	action(model.ServerActionRestart)

	s = wait()
	if s.OperationState != model.OperationFailed {
		t.Fatal("expected quota rejection", s)
	}

	_, err = d.Servers.Create(ctx, competitor)
	if !errors.Is(err, ErrServerConflict) || !strings.Contains(err.Error(), "disk capacity") {
		t.Fatal("released capacity of live volume", err)
	}

	q.used.Store(4)
	action(model.ServerActionStart)

	s = wait()
	if s.RestartRequired || s.State != model.RuntimeStateRunning || s.VerifiedDiskMB == nil || *s.VerifiedDiskMB != 8 {
		t.Fatal("new configuration not applied", s)
	}

	if _, err := d.Servers.Create(ctx, competitor); err != nil {
		t.Fatal("old resources were not released", err)
	}
}
