package repository_test

import (
	"errors"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"
)

func TestPluginOperationTracksOnlyItsServerGrant(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx := t.Context()
	store := repository.NewPluginRepository(db.ORM())
	activity := repository.NewActivityRepository(db.ORM())

	admin := database.User{Username: "approver", RoleID: database.AdminRole}
	if err := db.ORM().Create(&admin).Error; err != nil {
		t.Fatal(err)
	}

	item := enableOperationPlugin(t, store, admin.ID, "test.operations", plugins.PermissionServerPower, "first", "second")
	publishPluginEvent(t, db, gameFact("first", "queued"))

	work := claimPlugin(t, store)
	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunDelivered, ServerAction: model.ServerActionRestart}); err != nil {
		t.Fatal(err)
	}

	runs, err := activity.Pending(ctx)
	if err != nil || len(runs) != 1 {
		t.Fatal(runs, err)
	}

	item.Settings = map[string]string{"channel": "updated"}
	item = savePlugin(t, store, item, plugins.Enabled)
	item.ServerIDs = []string{"second", "first"}
	item = savePlugin(t, store, item, plugins.Enabled)
	item.ServerIDs = []string{"first"}
	item = savePlugin(t, store, item, plugins.Enabled)

	if err := activity.CheckPluginOperation(ctx, runs[0]); err != nil {
		t.Fatal("unrelated edits revoked the accepted operation", err)
	}

	item.ServerIDs = nil
	item = savePlugin(t, store, item, plugins.Enabled)
	item.ServerIDs = []string{"first"}
	savePlugin(t, store, item, plugins.Enabled)

	if err := activity.CheckPluginOperation(ctx, runs[0]); !errors.Is(err, repository.ErrAccessDenied) {
		t.Fatal("reassignment revived a revoked operation", err)
	}
}

func enableOperationPlugin(t *testing.T, store *repository.PluginRepository, admin int64, id, permission string, servers ...string) plugins.Installation {
	t.Helper()

	item := plugins.Installation{
		Manifest: plugins.Manifest{ID: id, Version: "1.0.0", Permissions: []string{"events.game", permission}},
		Digest:   "digest", ModuleDigest: "module", Generation: "initial", State: plugins.Installed, ServerIDs: servers,
	}
	if err := store.Create(t.Context(), item); err != nil {
		t.Fatal(err)
	}

	item.ApprovedBy = admin

	return savePlugin(t, store, item, plugins.Enabled)
}

func TestPluginOperationAdmission(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx := t.Context()
	store := repository.NewPluginRepository(db.ORM())

	admin := database.User{Username: "reviewer", RoleID: database.AdminRole}
	if err := db.ORM().Create(&admin).Error; err != nil {
		t.Fatal(err)
	}

	run := func(item plugins.Installation, id string, op model.ServerAction, state plugins.RunState, want plugins.ServerActionOutcome) {
		t.Helper()
		publishPluginEvent(t, db, gameFact("first", id))
		work := claimPlugin(t, store)

		result := repository.PluginResult{State: state, ServerAction: op}
		if _, err := store.Finish(ctx, work, result); err != nil {
			t.Fatal(err)
		}

		if _, err := store.Finish(ctx, work, result); !errors.Is(err, plugins.ErrConflict) {
			t.Fatal("settled invocation was re-used", err)
		}

		rows := pluginActivity(t, store, item.Manifest.ID)
		if len(rows) == 0 || rows[0].ServerActionOutcome != want || rows[0].State != state {
			t.Fatal(id, rows)
		}

		if want == plugins.ActionAccepted {
			operation, err := repository.NewActivityRepository(db.ORM()).Run(ctx, rows[0].OperationID)
			if err != nil || !rows[0].OperationAvailable || operation.PluginID != item.Manifest.ID || operation.ServerID != work.ServerID || operation.Action != op {
				t.Fatal("accepted run linked to the wrong operation", id, operation, err)
			}
		} else if rows[0].OperationID != "" || rows[0].OperationAvailable {
			t.Fatal("unaccepted run linked to an operation", id, rows[0])
		}
	}

	item := enableOperationPlugin(t, store, admin.ID, "example.restart", plugins.PermissionServerPower, "first")
	run(item, "failed", model.ServerActionRestart, plugins.RunFailed, "")
	run(item, "wrong-permission", model.ServerActionBackup, plugins.RunDelivered, plugins.ActionDenied)
	run(item, "accepted", model.ServerActionRestart, plugins.RunDelivered, plugins.ActionAccepted)

	item = savePlugin(t, store, item, plugins.Disabled)
	if err := store.Remove(ctx, item.Manifest.ID, item.Generation); err != nil {
		t.Fatal(err)
	}

	other := enableOperationPlugin(t, store, admin.ID, "example.backup", plugins.PermissionServerBackup, "first")
	run(other, "other-plugin", model.ServerActionBackup, plugins.RunDelivered, plugins.ActionCooldown)

	activity := repository.NewActivityRepository(db.ORM())

	runs, err := activity.Pending(ctx)
	if err != nil || len(runs) != 1 || runs[0].Action != model.ServerActionRestart || runs[0].ServerID != "first" || !errors.Is(activity.CheckPluginOperation(ctx, runs[0]), repository.ErrAccessDenied) {
		t.Fatal("revoked operation still authorized or cooldown bypassed", runs, err)
	}

	if err := db.ORM().Model(&runs[0]).Updates(map[string]any{"state": execution.Failed, "finished_at": 1}).Error; err != nil {
		t.Fatal(err)
	}

	run(other, "after-cooldown", model.ServerActionBackup, plugins.RunDelivered, plugins.ActionAccepted)

	if err := db.ORM().Model(&admin).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}

	run(other, "disabled-approver", model.ServerActionBackup, plugins.RunDelivered, plugins.ActionDenied)

	accepted := pluginActivity(t, store, other.Manifest.ID)[1]
	if err := db.ORM().Model(&database.ScheduleRun{}).Where("id = ?", accepted.OperationID).
		Updates(map[string]any{"state": execution.Succeeded, "finished_at": 1}).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := activity.PruneHistory(ctx, repository.HistoryCutoffs{Operations: time.Now()}); err != nil {
		t.Fatal(err)
	}

	retained := pluginActivity(t, store, other.Manifest.ID)[1]
	if retained.OperationAvailable || retained.OperationID != accepted.OperationID {
		t.Fatal("pruned operation should retain its ID but not its link", retained)
	}
}
