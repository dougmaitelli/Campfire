//go:build !production

package devmock

import (
	"slices"
	"testing"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

func TestMockSteamGameUpdates(t *testing.T) {
	r, db, auth, _ := fixture(t)
	ctx := t.Context()
	panel := configurationServices(r)

	_, _, features := r.SparkFeatures("mock-europe")
	if !slices.Contains(features, protocol.CapabilitySteamCMD) {
		t.Fatal("missing advertised installer")
	}

	action := func(id string, a model.ServerAction) model.RuntimeStatus {
		t.Helper()

		status, err := panel.Action(ctx, id, a)
		if err != nil {
			t.Fatal(id, a, err)
		}

		return status
	}

	const id = "valheim-meadows"
	for _, example := range []struct {
		id        string
		available bool
	}{{id, true}, {"valheim-plains", false}} {
		status := action(example.id, model.ServerActionStatus)
		if !status.SteamCMD || status.State != model.RuntimeStateRunning || status.GameUpdateAvailable != example.available {
			t.Fatal(example, status)
		}
	}

	if _, err := panel.Action(ctx, id, model.ServerActionInstall); err == nil {
		t.Fatal("accepted first-time install on running game")
	}

	if before := action(id, model.ServerActionStatus); before.State != model.RuntimeStateRunning || !before.GameUpdateAvailable {
		t.Fatal("rejected install mutated mock", before)
	}

	status := action(id, model.ServerActionUpdate)
	if status.State != model.RuntimeStateStopped || status.GameUpdateAvailable {
		t.Fatal("not stopped and current", status)
	}

	var err error

	r, err = New(ctx, db.ORM(), auth)
	if err != nil {
		t.Fatal(err)
	}

	panel = configurationServices(r)

	action(id, model.ServerActionStart)

	status = settleRuntime(t, r, model.Server{ID: id, ServerConfiguration: model.ServerConfiguration{SparkID: "mock-europe"}})
	if status.State != model.RuntimeStateRunning || status.GameUpdateAvailable {
		t.Fatal("update was lost on restart", status)
	}

	if _, err := panel.Console(ctx, id, "mock-steam outdated", false); err != nil {
		t.Fatal(err)
	}

	if !action(id, model.ServerActionStatus).GameUpdateAvailable || action("valheim-plains", model.ServerActionStatus).GameUpdateAvailable {
		t.Fatal("mock reset affected the wrong servers")
	}
}
