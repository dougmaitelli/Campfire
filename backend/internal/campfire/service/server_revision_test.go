package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

type stagedConfigurationRouter struct {
	*transferRouter
	fail       bool
	deliveries int
}

func (r *stagedConfigurationRouter) Deploy(ctx context.Context, id string, input model.Deployment) (model.ConfigurationReceipt, error) {
	r.deliveries++
	if r.fail {
		return model.ConfigurationReceipt{}, errors.New("Spark disconnected")
	}

	return r.transferRouter.Deploy(ctx, id, input)
}

func TestRunningEmberUpdatesApplyBackupPathsWithoutRestart(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Lifecycle
	ctx := t.Context()
	wait := func(pending bool) model.RuntimeStatus {
		t.Helper()

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if err := d.syncChanged(ctx, f.server.ID); err != nil {
				t.Fatal(err)
			}

			status, err := d.Action(ctx, f.server.ID, model.ServerActionStatus)
			if err == nil && !status.Busy && status.State == model.RuntimeStateRunning && status.RestartRequired == pending {
				return status
			}

			time.Sleep(10 * time.Millisecond)
		}

		t.Fatal("server did not reach expected restart state", pending)

		return model.RuntimeStatus{}
	}

	if _, err := d.Action(ctx, f.server.ID, model.ServerActionStart); err != nil {
		t.Fatal(err)
	}

	original := wait(false)
	router := &stagedConfigurationRouter{transferRouter: f.router}
	d.configuration = router

	ember, err := d.Embers.Get(ctx, f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	ember.SavedataPaths = []model.SavedataPath{{Path: "world"}}
	if _, err := d.Embers.Replace(ctx, ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	status := wait(false)
	if status.OperationID != original.OperationID {
		t.Fatal("applying save paths changed the running process", status)
	}

	options, err := d.backupOptions(ctx, f.server.ID, model.BackupModeSavedata)
	if err != nil || len(options.Paths) != 1 || options.Paths[0].Path != "world" {
		t.Fatal("save paths were not immediately available", options, err)
	}

	if router.deliveries != 0 {
		t.Fatal("save paths unnecessarily replaced the container deployment", router.deliveries)
	}

	input := f.server.ServerConfiguration

	input.StartupOverride = "sleep 5000"
	if _, err := d.Servers.Update(ctx, f.server.ID, input); err != nil {
		t.Fatal(err)
	}

	router.fail = true

	if err := d.syncChanged(ctx, f.server.ID); err == nil {
		t.Fatal("disconnected Spark unexpectedly acknowledged configuration")
	}

	pending, err := d.Servers.Get(ctx, f.server.ID)
	if err != nil || !pending.DeploymentSyncRequired || pending.EmberReviewRequired || pending.EmberHash != f.server.EmberHash {
		t.Fatal("failed delivery cleared the pending deployment", pending, err)
	}

	router.fail = false

	status = wait(true)
	if status.OperationID != original.OperationID {
		t.Fatal("saving container settings restarted the server", status)
	}

	for range 3 {
		wait(true)
	}

	if router.deliveries != 2 {
		t.Fatal("unchanged configuration was delivered repeatedly", router.deliveries)
	}

	if _, err := d.Action(ctx, f.server.ID, model.ServerActionStart); err != nil {
		t.Fatal(err)
	}

	wait(true)

	if _, err := d.Action(ctx, f.server.ID, model.ServerActionRestart); err != nil {
		t.Fatal(err)
	}

	wait(false)
}

func TestRunningMemoryDecreaseRetainsCapacityUntilStopOrRestart(t *testing.T) {
	for _, action := range []model.ServerAction{model.ServerActionStop, model.ServerActionRestart} {
		t.Run(string(action), func(t *testing.T) {
			f := newTransferFixture(t)
			d, ctx := f.service.Lifecycle, t.Context()
			wait := func(state model.RuntimeState, pending bool) model.RuntimeStatus {
				t.Helper()

				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
					status, err := d.Action(ctx, f.server.ID, model.ServerActionStatus)
					if err != nil {
						t.Fatal(err)
					}

					if !status.Busy && status.State == state && status.RestartRequired == pending {
						return status
					}

					time.Sleep(10 * time.Millisecond)
				}

				t.Fatalf("did not reach %s (restart required: %t)", state, pending)

				return model.RuntimeStatus{}
			}

			if _, err := d.Action(ctx, f.server.ID, model.ServerActionStart); err != nil {
				t.Fatal(err)
			}

			original := wait(model.RuntimeStateRunning, false)

			input := f.server.ServerConfiguration
			for _, limit := range []int64{96, 64} {
				input.MemoryMB = limit

				saved, err := d.Servers.Update(ctx, f.server.ID, input)
				if err != nil || saved.MemoryMB != limit || saved.RetainedReservation == nil || saved.RetainedReservation.MemoryMB != 128 {
					t.Fatalf("memory edit: %#v, %v", saved, err)
				}
			}

			competitor := input
			competitor.Name = "Another world"

			competitor.Ports = append([]model.ServerPort(nil), input.Ports...)
			competitor.Ports[0].HostPort++
			assertHeld := func() {
				t.Helper()

				if _, err := d.Servers.Create(ctx, competitor); !errors.Is(err, ErrServerConflict) {
					t.Fatalf("expected capacity conflict, got %v", err)
				}
			}
			// Status on the old deployment is not evidence that the edit applied.
			wait(model.RuntimeStateRunning, false)
			assertHeld()

			if err := d.syncChanged(ctx, f.server.ID); err != nil {
				t.Fatal(err)
			}

			if status := wait(model.RuntimeStateRunning, true); status.OperationID != original.OperationID {
				t.Fatal("save restarted the server")
			}

			assertHeld()

			if _, err := d.Action(ctx, f.server.ID, action); err != nil {
				t.Fatal(err)
			}

			state := model.RuntimeStateStopped
			if action == model.ServerActionRestart {
				state = model.RuntimeStateRunning
			}

			wait(state, false)

			if _, err := d.Servers.Create(ctx, competitor); err != nil {
				t.Fatalf("capacity not released: %v", err)
			}
		})
	}
}

func TestEmberReviewRetainsBusyAndReservationGuards(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Lifecycle

	ember, err := d.Embers.Get(t.Context(), f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	ember.Variables = append(ember.Variables, model.Variable{Name: "NEW_SETTING", Default: "valid", Editable: true})
	if _, err := d.Embers.Replace(t.Context(), ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	d.actions = &activityRuntime{status: model.RuntimeStatus{ServerID: f.server.ID, State: model.RuntimeStateRunning, Busy: true}}

	proposal := ember.ProposedServerConfiguration(f.server.ServerConfiguration)
	if _, err := d.Servers.ApplyEmber(t.Context(), f.server.ID, ember.ID, proposal); !errors.Is(err, ErrServerActive) {
		t.Fatal("server-value review bypassed busy guard", err)
	}

	d.actions = &activityRuntime{status: model.RuntimeStatus{ServerID: f.server.ID, State: model.RuntimeStateRunning}}
	input := proposal

	input.Ports = append([]model.ServerPort(nil), input.Ports...)
	input.Ports[0].HostPort++

	saved, err := d.Servers.ApplyEmber(t.Context(), f.server.ID, ember.ID, input)
	if err != nil || saved.RetainedReservation == nil || saved.RetainedReservation.Ports[0].HostPort != f.server.Ports[0].HostPort {
		t.Fatal("running Ember update did not retain active port", err)
	}
}

func TestPendingEmberReviewUsesAcknowledgedDeployment(t *testing.T) {
	f := newTransferFixture(t)
	d, ctx := f.service.Lifecycle, t.Context()
	router := &stagedConfigurationRouter{transferRouter: f.router, fail: true}
	d.configuration = router

	ember, err := d.Embers.Get(ctx, f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	ember.Images = map[string]string{"Replacement": "alpine:3.23"}
	if _, err := d.Embers.Replace(ctx, ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	server, err := d.Servers.Get(ctx, f.server.ID)
	if err != nil || !server.EmberReviewRequired || server.EmberHash != f.server.EmberHash {
		t.Fatal("lost the deployed revision during review", server, err)
	}

	if _, err := d.Action(ctx, server.ID, model.ServerActionInstall); !errors.Is(err, ErrInvalidServer) {
		t.Fatal("first installation did not require review", err)
	}

	if _, err := f.service.Begin(ctx, server.ID, "target", f.ports); !errors.Is(err, ErrInvalidServer) {
		t.Fatal("transfer did not require review", err)
	}

	docker, ok := f.source.Docker.(*transferDocker)
	if !ok {
		t.Fatalf("unexpected source Docker implementation: %T", f.source.Docker)
	}

	docker.registryOffline = true

	if _, err := d.Action(ctx, server.ID, model.ServerActionReinstall); err != nil {
		t.Fatal(err)
	}

	if status := waitIdleReservationStatus(t, d, server.ID); status.State != model.RuntimeStateNotInstalled || status.OperationState != model.OperationFailed {
		t.Fatal("expected a failed reinstall", status)
	}

	docker.registryOffline = false

	if _, err := d.Reinstall(ctx, server.ID, model.ReinstallKeep); err != nil {
		t.Fatal("review blocked recovery with the deployed installer", err)
	}

	if status := waitIdleReservationStatus(t, d, server.ID); status.State != model.RuntimeStateStopped || status.OperationState != model.OperationSucceeded {
		t.Fatal("reinstall retry failed", status)
	}

	for _, action := range []model.ServerAction{model.ServerActionUpdate, model.ServerActionReinstall, model.ServerActionStart, model.ServerActionRestart, model.ServerActionUpdateRuntime, model.ServerActionStop} {
		if _, err := d.Action(ctx, server.ID, action); err != nil {
			t.Fatalf("%s: %v", action, err)
		}

		status := waitIdleReservationStatus(t, d, server.ID)
		if status.Operation != action || status.OperationState != model.OperationSucceeded {
			t.Fatalf("%s: %+v", action, status)
		}
	}

	if router.deliveries != 0 {
		t.Fatal("maintenance tried to deploy the new Ember", router.deliveries)
	}
}

func TestPendingReviewCannotReuseReleasedPorts(t *testing.T) {
	for _, synced := range []bool{false, true} {
		f := newTransferFixture(t)
		d, ctx := f.service.Lifecycle, t.Context()
		next := f.server.ServerConfiguration

		next.Ports[0].HostPort++
		if _, err := d.Servers.Update(ctx, f.server.ID, next); err != nil {
			t.Fatal(err)
		}

		if synced {
			if _, err := d.Sync(ctx, f.server.ID); err != nil {
				t.Fatal(err)
			}
		}

		ember, err := d.Embers.Get(ctx, next.EmberID)
		if err != nil {
			t.Fatal(err)
		}

		ember.Images = map[string]string{"Replacement": "alpine:3.23"}
		if _, err := d.Embers.Replace(ctx, ember.ID, ember); err != nil {
			t.Fatal(err)
		}

		// A panel restart loses the delivery cache, not the allocation guard.
		d.delivered = nil

		if !synced {
			for _, action := range []model.ServerAction{model.ServerActionStart, model.ServerActionRestart, model.ServerActionUpdate, model.ServerActionReinstall, model.ServerActionUpdateRuntime} {
				if _, err := d.Action(ctx, f.server.ID, action); !errors.Is(err, ErrServerConflict) {
					t.Fatal(action, "could reuse the old port", err)
				}
			}

			continue
		}

		if _, err := d.Action(ctx, f.server.ID, model.ServerActionStart); err != nil || waitIdleReservationStatus(t, d, f.server.ID).State != model.RuntimeStateRunning {
			t.Fatal("review blocked a start with the new port", err)
		}
	}
}

func TestPendingCompatibleServerValuesDoNotBlockLatestBackupMetadata(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Lifecycle

	ember, err := d.Embers.Get(t.Context(), f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	ember.Variables = append(ember.Variables, model.Variable{Name: "NEW_OPTIONAL_VALUE", Editable: true})

	ember.SavedataPaths = []model.SavedataPath{{Path: "world.bin", Required: true}}
	if _, err := d.Embers.Replace(t.Context(), ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	server, err := d.Servers.Get(t.Context(), f.server.ID)
	if err != nil || !server.EmberReviewRequired || !server.SavedataAvailable {
		t.Fatal("new compatible value bypassed review or disabled save-data backups", server, err)
	}

	if err := d.syncChanged(t.Context(), server.ID); err != nil {
		t.Fatal("background delivery did not skip pending review", err)
	}

	if _, err := d.Sync(t.Context(), server.ID); !errors.Is(err, ErrInvalidServer) {
		t.Fatal("synchronization silently added a server value", err)
	}

	for _, mode := range []model.BackupMode{model.BackupModeFull, model.BackupModeSavedata} {
		options, err := d.backupOptions(t.Context(), server.ID, mode)
		if err != nil || options.Definition != nil || options.EmberRevision != model.EmberHash(ember) {
			t.Fatal("pending review blocked backup data or misrepresented portable configuration", options, err)
		}

		if mode == model.BackupModeSavedata && (len(options.Paths) != 1 || options.Paths[0].Path != "world.bin") {
			t.Fatal("backup did not use the latest save paths", options)
		}
	}

	proposal := ember.ProposedServerConfiguration(server.ServerConfiguration)
	if _, err := d.Servers.ApplyEmber(t.Context(), server.ID, ember.ID, proposal); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Sync(t.Context(), server.ID); err != nil {
		t.Fatal("reviewed values did not become synchronizable", err)
	}
}

func TestServerReviewRejectsAnEmberChangedSinceOpeningTheWizard(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Lifecycle

	ember, err := d.Embers.Get(t.Context(), f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	ember.Variables = append(ember.Variables, model.Variable{Name: "NEW_VALUE", Default: "one", Editable: true})

	ember, err = d.Embers.Replace(t.Context(), ember.ID, ember)
	if err != nil {
		t.Fatal(err)
	}

	expected := ember.Revision
	proposal := ember.ProposedServerConfiguration(f.server.ServerConfiguration)

	ember.Variables[0].Default = "two"
	if _, err := d.Embers.Replace(t.Context(), ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Servers.ApplyEmber(t.Context(), f.server.ID, ember.ID, proposal, expected); !errors.Is(err, ErrServerConflict) {
		t.Fatal("stale review was accepted", err)
	}
}
