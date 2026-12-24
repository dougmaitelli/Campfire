package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

type priorConfigureRouter struct {
	*backupTestRouter
	configures int
	upgraded   bool
}

func (r *priorConfigureRouter) Deploy(ctx context.Context, id string, d model.Deployment) (model.ConfigurationReceipt, error) {
	r.configures++
	if r.upgraded {
		return r.backupTestRouter.Deploy(ctx, id, d)
	}

	return model.ConfigurationReceipt{}, protocol.Require([]string{"server.configure.v2"}, protocol.CapabilityConfigure)
}

func (r *priorConfigureRouter) SparkFeatures(string) (int, string, []string) {
	if r.upgraded {
		return protocol.ProtocolVersion, "current", protocol.SupportedCapabilities()
	}

	return protocol.ProtocolVersion, "old", []string{"server.configure.v2", protocol.CapabilityLifecycle}
}

func TestConfigurationUpgradePreservesLocalLifecycle(t *testing.T) {
	f, backups, _, router := backupFixture(t)
	d := backups.Lifecycle
	old := &priorConfigureRouter{backupTestRouter: router}
	d.configuration = old
	d.Sparks.connectivity = old
	ctx := t.Context()

	ember, err := d.Embers.Get(ctx, f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	ember.StartupMode = model.StartupImage
	if _, err := d.Embers.Replace(ctx, ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	input := f.server.ServerConfiguration
	input.Name = "Renamed"

	if _, err := d.Servers.Update(ctx, f.server.ID, input); err != nil {
		t.Fatal(err)
	}

	for _, edit := range []func(*model.ServerConfiguration){
		func(c *model.ServerConfiguration) { c.Ports = f.ports },
		func(c *model.ServerConfiguration) { c.CPULimit /= 2 },
		func(c *model.ServerConfiguration) { c.MemoryMB /= 2 },
		func(c *model.ServerConfiguration) { c.DiskMB /= 2 },
	} {
		changed := input
		edit(&changed)

		if _, err := d.Servers.Update(ctx, f.server.ID, changed); !errors.Is(err, ErrServerActive) {
			t.Fatal("stopped server released a still-usable reservation", err)
		}
	}

	var unsupported *protocol.CommandError

	if status, err := d.Action(ctx, f.server.ID, model.ServerActionStatus); err != nil || status.CanUpdateRuntime {
		t.Fatal("old Spark offered a runtime image update", status, err)
	}

	if _, err := d.Action(ctx, f.server.ID, model.ServerActionUpdateRuntime); !errors.As(err, &unsupported) || unsupported.Code != protocol.ErrorUnsupportedCapability || old.configures != 0 {
		t.Fatal("old Spark received a runtime image update", old.configures, err)
	}

	if _, err := d.Sync(ctx, f.server.ID); !errors.As(err, &unsupported) || unsupported.Code != protocol.ErrorUnsupportedCapability {
		t.Fatal("expected upgrade before configuration delivery", err)
	}

	for _, action := range []model.ServerAction{model.ServerActionStart, model.ServerActionRestart} {
		status, err := d.Action(ctx, f.server.ID, action)
		deadline := time.Now().Add(5 * time.Second)

		for err == nil && status.Busy && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)

			status, err = d.Action(ctx, f.server.ID, model.ServerActionStatus)
		}

		if err != nil || status.Busy || status.State != model.RuntimeStateRunning || status.Error != "" || old.configures != 1 {
			t.Fatal("local lifecycle failed or tried to configure", action, status, old.configures, err)
		}
	}

	saved, err := d.Servers.Get(ctx, f.server.ID)
	if err != nil || !saved.DeploymentSyncRequired || saved.EmberHash != f.server.EmberHash {
		t.Fatal("pending changes were acknowledged", err)
	}

	if err := d.Delete(ctx, f.server.ID); err != nil || old.configures != 1 {
		t.Fatal("deletion should not send another configuration", old.configures, err)
	}
}

func TestStatusCollectionResumesConfigurationAfterUpgrade(t *testing.T) {
	f, backups, _, router := backupFixture(t)
	d := backups.Lifecycle
	peer := &priorConfigureRouter{backupTestRouter: router}
	d.configuration, d.Sparks.connectivity = peer, peer
	d.History = NewResourceHistoryService(repository.NewResourceHistoryRepository(f.db.ORM()), d)
	collector := NewRuntimeStatusService(d)

	input := f.server.ServerConfiguration
	input.StartupOverride = "echo next"

	if _, err := d.Servers.Update(t.Context(), f.server.ID, input); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := collector.Collect(t.Context()); err != nil || peer.configures != 0 || d.CachedState(f.server.ID, f.server.SparkID) != model.RuntimeStateStopped {
			t.Fatal("expected status only", peer.configures, d.CachedState(f.server.ID, f.server.SparkID), err)
		}
	}

	peer.upgraded = true
	if err := collector.Collect(t.Context()); err != nil || peer.configures != 1 {
		t.Fatal("collector did not synchronize after upgrade", peer.configures, err)
	}

	saved, err := d.Servers.Get(t.Context(), f.server.ID)
	if err != nil || saved.DeploymentSyncRequired {
		t.Fatal("pending configuration was not acknowledged", err)
	}
}
