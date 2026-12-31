package repository_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/integrations"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/serverevents"
)

func upgradeDeliveryStore(t *testing.T, db *database.Database, source string) *database.Database {
	t.Helper()

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 26").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = upgraded.Close() })

	return upgraded
}

func TestPluginUpdateUpgradeLeavesExistingSourcesOptedOut(t *testing.T) {
	db, _, source := integrationStore(t)
	item := installUpdatablePlugin(t, repository.NewPluginRepository(db.ORM()))

	for _, column := range []string{"update_checked_at", "update_available", "update_version", "update_digest", "update_error", "update_automatic"} {
		if err := db.ORM().Exec("ALTER TABLE plugins DROP COLUMN " + column).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 32").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = upgraded.Close() })

	store := repository.NewPluginRepository(upgraded.ORM())
	got, err := store.UpdateSource(t.Context(), item.Manifest.ID)
	want := plugins.UpdateStatus{ID: item.Manifest.ID, Revision: item.Generation}

	if err != nil || got.UpdateStatus != want || got.Manifest.UpdateURL != item.Manifest.UpdateURL || got.InstalledDigest != item.Digest {
		t.Fatal("upgrade changed the installed package or enabled discovery", got, err)
	}
}

func TestPluginManualPermissionUpgrade(t *testing.T) {
	db, _, source := integrationStore(t)
	if err := db.ORM().Where("permission = ?", accessperm.ServerPluginsRun).Delete(&database.RolePermission{}).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Migrator().DropTable(&database.PluginManualReceipt{}); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("ALTER TABLE plugin_runs DROP COLUMN delegated").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 30").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = upgraded.Close() })

	if !upgraded.ORM().Migrator().HasTable(&database.PluginManualReceipt{}) || !upgraded.ORM().Migrator().HasColumn(&database.PluginRun{}, "Delegated") {
		t.Fatal("upgrade did not install delegated run admission and health tracking")
	}

	var roles []int64
	if err := upgraded.ORM().Model(&database.RolePermission{}).Where("permission = ?", accessperm.ServerPluginsRun).
		Pluck("role_id", &roles).Error; err != nil || len(roles) != 1 || roles[0] != database.OwnerRole {
		t.Fatal("only the built-in owner role should gain manual plugin actions", roles, err)
	}
}

func TestPluginNotificationUpgradePreservesInbox(t *testing.T) {
	db, _, source := integrationStore(t)

	item := database.Notification{Title: "Existing alert", Kind: "alert", TargetType: "server", TargetID: "first"}
	if err := db.ORM().Create(&item).Error; err != nil {
		t.Fatal(err)
	}

	for _, query := range []string{
		"DROP INDEX idx_notifications_plugin_time",
		"DROP INDEX idx_notifications_expiry",
		"ALTER TABLE notifications DROP COLUMN plugin_id",
		"ALTER TABLE notifications DROP COLUMN plugin_title",
		"ALTER TABLE plugin_runs DROP COLUMN notice_outcome",
		"UPDATE schema_migrations SET version = 27",
	} {
		if err := db.ORM().Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = upgraded.Close() })

	var old database.Notification
	if err := upgraded.ORM().Take(&old, item.ID).Error; err != nil || old.Title != item.Title || old.PluginID != "" {
		t.Fatal("legacy inbox entry changed", old, err)
	}

	store := repository.NewPluginRepository(upgraded.ORM())
	enableNotifier(t, store, "first")
	publishPluginEvent(t, upgraded, gameFact("first", "join"))
	w := claimPlugin(t, store)

	result := repository.PluginResult{State: plugins.RunDelivered, Notice: &plugins.Notice{Title: "New", Body: "Server ready"}}
	if _, err := store.Finish(t.Context(), w, result); err != nil {
		t.Fatal(err)
	}

	var created database.Notification
	if err := upgraded.ORM().Where("plugin_id = ?", w.PluginID).Take(&created).Error; err != nil || created.Body != result.Notice.Body {
		t.Fatal("plugin could not notify after upgrade", created, err)
	}
}

func TestPluginUpgradeRetiresInterruptedRequestsWithoutReplay(t *testing.T) {
	db, _, source := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())

	item := plugins.Installation{
		Manifest: plugins.Manifest{ID: "test.events", Permissions: []string{"events.game", "http"}},
		Digest:   "no-storage", ModuleDigest: "module", Generation: "initial", State: plugins.Installed, ServerIDs: []string{"first"},
	}
	if err := store.Create(ctx, item); err != nil {
		t.Fatal(err)
	}

	item = savePlugin(t, store, item, plugins.Enabled)
	publishPluginEvent(t, db, gameFact("first", "verified"))

	verified := claimPlugin(t, store)
	if _, err := store.Finish(ctx, verified, repository.PluginResult{State: plugins.RunFailed}); err != nil {
		t.Fatal(err)
	}

	publishPluginEvent(t, db, gameFact("first", "interrupted"))

	work := claimPlugin(t, store)
	if err := store.BeforeSend(ctx, work); err != nil {
		t.Fatal(err)
	}

	const oldError = "plugin.delivery_uncertain"

	run := database.ScheduleRun{ID: "legacy", Action: database.ScheduleActionPlugin, PluginID: item.Manifest.ID, State: execution.Interrupted, Message: oldError, FinishedAt: 123}
	if err := db.ORM().Create(&run).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.PluginRun{}).Where("id = ?", work.ID).
		Updates(map[string]any{"state": "uncertain", "error": oldError, "schedule_run_id": run.ID}).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.Plugin{}).Where("id = ?", item.Manifest.ID).Update("error", oldError).Error; err != nil {
		t.Fatal(err)
	}

	upgraded := upgradeDeliveryStore(t, db, source)
	store = repository.NewPluginRepository(upgraded.ORM())

	current, err := store.Get(ctx, item.Manifest.ID)
	if err != nil || current.Error != plugins.RequestFailed || current.Failures != 1 || current.State != plugins.Enabled {
		t.Fatal("upgrade changed failure accounting or kept the old diagnostic", current, err)
	}

	ended, err := repository.NewActivityRepository(upgraded.ORM()).Run(ctx, run.ID)
	if err != nil || ended.State != execution.Failed || ended.Message != plugins.RequestFailed || ended.FinishedAt != run.FinishedAt {
		t.Fatal("upgrade lost the failed schedule outcome", ended, err)
	}

	var stored database.PluginRun
	if err := upgraded.ORM().Take(&stored, work.ID).Error; err != nil || stored.Payload != nil || stored.Lease != "" || stored.NextAttemptAt != 0 {
		t.Fatal("upgrade retained stale work", err)
	}

	runs := pluginActivity(t, store, item.Manifest.ID)
	if runs[0].State != plugins.RunFailed || runs[0].Error != plugins.RequestFailed || runs[0].CanRetry || runs[0].RetryBlocked != plugins.RequestFailed || !runs[1].CanRetry {
		t.Fatal("upgrade changed retry eligibility", runs)
	}

	if err := store.Retry(ctx, work.PluginID, work.ID, work.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("upgrade permitted replay of an interrupted request", err)
	}

	if err := store.Retry(ctx, verified.PluginID, verified.ID, verified.Revision); err != nil {
		t.Fatal("upgrade lost a verified failure", err)
	}

	if next := claimPlugin(t, store); next.ID != verified.ID {
		t.Fatal("upgrade replayed an interrupted request", next)
	}
}

func TestPluginUpgradeFencesLegacyStorageWrites(t *testing.T) {
	for _, tc := range []struct {
		name     string
		state    plugins.RunState
		attempts int
	}{
		{"crash", plugins.RunRunning, 1},
		{"automatic backoff", plugins.RunPending, 1},
		{"manual retry queued", plugins.RunPending, 0},
		{"manual retry available", plugins.RunFailed, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _, source := integrationStore(t)
			ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
			savePlugin(t, store, installPlugin(t, store, "test.events", "first"), plugins.Enabled)
			publishPluginEvent(t, db, gameFact("first", "attempted"))

			work := claimPlugin(t, store)
			if err := store.PutValue(ctx, work, "count", []byte("1")); err != nil {
				t.Fatal(err)
			}

			// Restore the pre-fence state without undoing the storage commit.
			run := database.ScheduleRun{ID: "legacy", Action: database.ScheduleActionPlugin, PluginID: work.PluginID, State: execution.Running}
			if err := db.ORM().Create(&run).Error; err != nil {
				t.Fatal(err)
			}

			if err := db.ORM().Model(&database.PluginRun{}).Where("id = ?", work.ID).Updates(map[string]any{
				"state": tc.state, "attempts": tc.attempts, "schedule_run_id": run.ID, "next_attempt_at": 1,
			}).Error; err != nil {
				t.Fatal(err)
			}

			publishPluginEvent(t, db, gameFact("first", "untouched"))
			upgraded := upgradeDeliveryStore(t, db, source)
			store = repository.NewPluginRepository(upgraded.ORM())

			var retired database.PluginRun
			if err := upgraded.ORM().Take(&retired, work.ID).Error; err != nil || retired.State != plugins.RunFailed ||
				retired.Error != plugins.RequestFailed || retired.Lease != "" || retired.NextAttemptAt != 0 || retired.Payload != nil {
				t.Fatal("legacy write not retired", retired, err)
			}

			ended, err := repository.NewActivityRepository(upgraded.ORM()).Run(ctx, run.ID)
			if err != nil || ended.State != execution.Failed || ended.Message != plugins.RequestFailed || ended.FinishedAt == 0 {
				t.Fatal("linked execution left active", ended, err)
			}

			if err := store.Retry(ctx, work.PluginID, work.ID, work.Revision); !errors.Is(err, plugins.ErrConflict) {
				t.Fatal("manual replay permitted", err)
			}

			next := claimPlugin(t, store)
			if count, err := store.GetValue(ctx, next, "count"); err != nil || next.ID == work.ID || string(count) != "1" {
				t.Fatal("expected only untouched work with original storage", next, count, err)
			}
		})
	}
}

func TestDeliveryUpgradeRetiresOnlyStoppedNotifications(t *testing.T) {
	db, _, source := integrationStore(t)
	rows := []database.IntegrationMessage{
		{EventID: "stopped", Category: serverevents.GameEvents, State: "uncertain"},
		{EventID: "global", Category: serverevents.GameEvents, State: "global_rate_limited_uncertain"},
		{EventID: "live", Category: serverevents.GameEvents, State: "uncertain", NextAttemptAt: 123},
		{EventID: integrations.CardEventID, Category: integrations.CardCategory, State: "uncertain"},
		{EventID: "rejected", Category: serverevents.GameEvents, State: "failed"},
	}

	for i := range rows {
		rows[i].BindingID, rows[i].Payload, rows[i].Error = "binding", json.RawMessage(`{}`), "original"
	}

	if err := db.ORM().Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	upgraded := upgradeDeliveryStore(t, db, source)

	var got []database.IntegrationMessage
	if err := upgraded.ORM().Order("id").Find(&got).Error; err != nil || len(got) != len(rows) {
		t.Fatal("upgrade lost notification history", got, err)
	}

	for i, row := range got {
		if i < 2 {
			if row.State != "unverified" || row.Error != "Delivery could not be confirmed. The message will not be sent again." || row.NextAttemptAt != 0 {
				t.Fatal("stopped message retained a confirmation prompt or retry", row)
			}
		} else if row.State != rows[i].State || row.Error != rows[i].Error || row.NextAttemptAt != rows[i].NextAttemptAt {
			t.Fatal("upgrade changed an unrelated message or card", row)
		}
	}
}

func TestPluginActionUpgradePreservesPendingEventsAndSchedules(t *testing.T) {
	db, _, source := integrationStore(t)
	ctx := t.Context()
	store := repository.NewPluginRepository(db.ORM())
	savePlugin(t, store, installPlugin(t, store, "test.events", "first"), plugins.Enabled)
	publishPluginEvent(t, db, gameFact("first", "waiting"))

	def := database.Schedule{ID: "existing", ServerID: "first", Action: "restart", Enabled: true, NextRunAt: 12345}
	if err := repository.NewActivityRepository(db.ORM()).SaveSchedule(ctx, &def, true); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		"DROP INDEX idx_schedule_runs_schedule_state",
		"CREATE INDEX idx_schedule_runs_schedule_id ON schedule_runs(schedule_id)",
		"ALTER TABLE schedules DROP COLUMN revision",
	} {
		if err := db.ORM().Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, column := range []string{
		"schedules DROP COLUMN plugin_id", "schedules DROP COLUMN plugin_digest", "schedules DROP COLUMN plugin_action", "schedules DROP COLUMN plugin_manual",
		"schedule_runs DROP COLUMN plugin_id", "schedule_runs DROP COLUMN plugin_digest", "schedule_runs DROP COLUMN plugin_action",
		"plugin_runs DROP COLUMN action_user_id", "plugin_runs DROP COLUMN schedule_run_id",
		"plugins DROP COLUMN approved_by", "schedule_runs DROP COLUMN plugin_operation_token", "plugin_grants DROP COLUMN operation_token",
		"audit_events DROP COLUMN plugin_id", "audit_events DROP COLUMN operation_id",
		"plugin_runs DROP COLUMN server_action", "plugin_runs DROP COLUMN server_action_outcome", "plugin_runs DROP COLUMN operation_id",
	} {
		if err := db.ORM().Exec("ALTER TABLE " + column).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 24").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = upgraded.Close() })

	got, err := repository.NewActivityRepository(upgraded.ORM()).Schedule(ctx, def.ID)
	if err != nil || got.Revision <= 0 || got.Action != def.Action || got.NextRunAt != def.NextRunAt || !got.Enabled || got.PluginID != "" {
		t.Fatal("migration changed existing schedule", got, err)
	}

	store = repository.NewPluginRepository(upgraded.ORM())

	work := claimPlugin(t, store)
	if _, ok := work.Trigger.(*plugins.EventTrigger); !ok || work.Type != "player.joined" {
		t.Fatal("pending event was not recoverable", work)
	}

	if runs := pluginActivity(t, store, work.PluginID); len(runs) != 1 || runs[0].ID != work.ID || runs[0].OperationID != "" {
		t.Fatal("legacy event missing or linked to an operation", runs)
	}
}

func TestPluginUpgradePreservesIntegrationsAndLimitsInstallations(t *testing.T) {
	db, _, source := integrationStore(t)

	ctx := t.Context()
	if err := db.ORM().Migrator().DropTable(&database.PluginWebhookReceipt{}, &database.PluginSecretCleanup{}, &database.PluginValue{}, &database.PluginRun{}, &database.PluginGrant{}, &database.Plugin{}); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 22").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = upgraded.Close() })

	binding, err := repository.NewIntegrationRepository(upgraded.ORM()).GetBinding(ctx, "binding")
	if err != nil || binding.ServerID != "first" || !binding.Enabled {
		t.Fatal("upgrade affected built-in notification routing", binding, err)
	}

	store := repository.NewPluginRepository(upgraded.ORM())

	var first plugins.Installation

	for i := range 32 {
		item := installPlugin(t, store, fmt.Sprintf("test.plugin%d", i), "first")
		if i == 0 {
			first = item
		}
	}

	extra := first

	extra.Manifest.ID = "test.extra"
	if err := store.Create(ctx, extra); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("unbounded installations", err)
	}

	if err := store.Remove(ctx, first.Manifest.ID, first.Generation); err != nil {
		t.Fatal(err)
	}

	savePlugin(t, store, installPlugin(t, store, extra.Manifest.ID, "first"), "enabled")
	publishPluginEvent(t, upgraded, gameFact("first", "upgraded"))

	work := claimPlugin(t, store)
	if err := store.PutValue(ctx, work, "key", []byte("persisted")); err != nil {
		t.Fatal(err)
	}

	if err := upgraded.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = reopened.Close() })

	store = repository.NewPluginRepository(reopened.ORM())
	if value, err := store.GetValue(ctx, work, "key"); err != nil || string(value) != "persisted" {
		t.Fatal("reopening lost storage or lease", value, err)
	}

	if all, err := store.List(ctx); err != nil || len(all) != 32 || all[0].ID != extra.Manifest.ID {
		t.Fatal("upgrade or removal lost inventory", len(all), err)
	}
}
