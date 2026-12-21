package repository_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/plugins"
)

func TestPluginManualBudgetPerCallerAndInstallation(t *testing.T) {
	db, store, _, def := actionSchedule(t)
	ctx := t.Context()

	item, err := store.Get(ctx, def.PluginID)
	if err != nil {
		t.Fatal(err)
	}

	item.ServerIDs = []string{"first", "second"}
	item = savePlugin(t, store, item, plugins.Enabled)
	other := item
	other.Manifest.ID = "test.other"
	other.State = plugins.Installed

	if err := store.Create(ctx, other); err != nil {
		t.Fatal(err)
	}

	other = savePlugin(t, store, other, plugins.Enabled)

	owner := database.User{Username: "owner", RoleID: database.UserRole}
	if err := db.ORM().Create(&owner).Error; err != nil {
		t.Fatal(err)
	}

	if err := repository.NewAccessRepository(db.ORM()).TransferOwner(ctx, def.ServerID, owner.ID); err != nil {
		t.Fatal(err)
	}

	for range 10 {
		if _, err := store.RunAction(ctx, def.PluginID, item.Generation, def.ServerID, "report", def.RunAsUserID); err != nil {
			t.Fatal(err)
		}
	}

	// Even after activity pruning and a repository restart, changing servers
	// and action IDs must not give the caller another budget.
	if err := db.ORM().Where("plugin_id = ?", def.PluginID).Delete(&database.PluginRun{}).Error; err != nil {
		t.Fatal(err)
	}

	store = repository.NewPluginRepository(db.ORM())
	if _, err := store.RunAction(ctx, def.PluginID, item.Generation, "second", "test", def.RunAsUserID); !errors.Is(err, plugins.ErrManualLimit) {
		t.Fatal("lost the per-installation limit", err)
	}

	if _, err := store.RunAction(ctx, def.PluginID, item.Generation, def.ServerID, "test", owner.ID); err != nil {
		t.Fatal("one caller consumed another's budget", err)
	}

	if _, err := store.RunAction(ctx, other.Manifest.ID, other.Generation, def.ServerID, "test", def.RunAsUserID); err != nil {
		t.Fatal("one installation consumed another's budget", err)
	}

	if err := db.ORM().Model(&database.PluginManualReceipt{}).Where("user_id = ? AND plugin_id = ?", def.RunAsUserID, def.PluginID).
		Update("accepted_at", time.Now().Add(-time.Minute).Unix()).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := store.RunAction(ctx, def.PluginID, item.Generation, "second", "test", def.RunAsUserID); err != nil {
		t.Fatal("expired admissions still blocked the caller", err)
	}

	var receipts int64
	if err := db.ORM().Model(&database.PluginManualReceipt{}).Count(&receipts).Error; err != nil || receipts != 3 {
		t.Fatal("expected only live admissions", receipts, err)
	}
}

func TestPluginManualQueueReserve(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx := t.Context()

	item, err := store.Get(ctx, def.PluginID)
	if err != nil {
		t.Fatal(err)
	}

	run := func() error {
		_, err := store.RunAction(ctx, def.PluginID, item.Generation, def.ServerID, "report", def.RunAsUserID)
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}

	failed := claimPlugin(t, store)
	if _, err := store.Finish(ctx, failed, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
		t.Fatal(err)
	}

	// Leave one direct action slot before the automation reserve.
	rows := make([]database.PluginRun, 191)
	for i := range rows {
		rows[i] = database.PluginRun{PluginID: def.PluginID, ServerID: def.ServerID, EventID: fmt.Sprint(i), State: plugins.RunPending}
	}

	if err := db.ORM().CreateInBatches(rows, 32).Error; err != nil {
		t.Fatal(err)
	}

	if err := run(); err != nil {
		t.Fatal("last direct slot was unavailable", err)
	}

	if err := run(); !errors.Is(err, plugins.ErrQueueFull) {
		t.Fatal("direct action took a reserved slot", err)
	}

	if err := store.Retry(ctx, def.PluginID, failed.ID, failed.Revision); !errors.Is(err, plugins.ErrQueueFull) {
		t.Fatal("direct retry took a reserved slot", err)
	}

	if scheduled, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), nil); err != nil || scheduled.State != execution.Running {
		t.Fatal("manual activity crowded out automation", scheduled, err)
	}
}

func TestPluginDelegatedResultsDoNotAffectSuspension(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx := t.Context()

	owner := database.User{Username: "owner", RoleID: database.UserRole}
	if err := db.ORM().Create(&owner).Error; err != nil {
		t.Fatal(err)
	}

	if err := repository.NewAccessRepository(db.ORM()).TransferOwner(ctx, def.ServerID, owner.ID); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.Plugin{}).Where("id = ?", def.PluginID).Updates(map[string]any{"failures": 4, "error": "prior"}).Error; err != nil {
		t.Fatal(err)
	}

	item, err := store.Get(ctx, def.PluginID)
	if err != nil {
		t.Fatal(err)
	}

	for range 3 {
		if _, err := store.RunAction(ctx, def.PluginID, item.Generation, def.ServerID, "report", owner.ID); err != nil {
			t.Fatal(err)
		}
	}

	failure := repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}

	failed := claimPlugin(t, store)
	if suspended, err := store.Finish(ctx, failed, failure); err != nil || suspended {
		t.Fatal("delegated failure suspended the installation", err)
	}

	if _, err := store.Finish(ctx, claimPlugin(t, store), repository.PluginResult{State: plugins.RunDelivered}); err != nil {
		t.Fatal(err)
	}

	lost := claimPlugin(t, store)
	if err := store.BeforeSend(ctx, lost); err != nil {
		t.Fatal(err)
	}

	expirePluginRun(t, db, lost.ID)

	if work, progressed, err := store.Claim(ctx); err != nil || !progressed || work != nil {
		t.Fatal("lost send was not recovered", work, err)
	}

	runs := pluginActivity(t, store, def.PluginID)
	if len(runs) != 3 || runs[0].Error != plugins.RequestFailed || runs[1].State != plugins.RunDelivered || runs[2].Error != failure.Message {
		t.Fatal("delegated results were not recorded", runs)
	}

	if current, err := store.Get(ctx, def.PluginID); err != nil || current.State != plugins.Enabled || current.Failures != 4 || current.Error != "prior" {
		t.Fatal("delegated results changed installation health", current, err)
	}

	if _, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), nil); err != nil {
		t.Fatal(err)
	}

	if suspended, err := store.Finish(ctx, claimPlugin(t, store), failure); err != nil || !suspended {
		t.Fatal("fifth automation failure did not suspend the plugin", err)
	}
}
