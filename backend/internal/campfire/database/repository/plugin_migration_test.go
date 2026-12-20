package repository_test

import (
	"errors"
	"fmt"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
)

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

	work := claimPlugin(t, repository.NewPluginRepository(upgraded.ORM()))
	if _, ok := work.Trigger.(*plugins.EventTrigger); !ok || work.Type != "player.joined" {
		t.Fatal("pending event was not recoverable", work)
	}
}

func TestPluginUpgradePreservesIntegrationsAndLimitsInstallations(t *testing.T) {
	db, _, source := integrationStore(t)

	ctx := t.Context()
	if err := db.ORM().Migrator().DropTable(&database.PluginSecretCleanup{}, &database.PluginValue{}, &database.PluginRun{}, &database.PluginGrant{}, &database.Plugin{}); err != nil {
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
