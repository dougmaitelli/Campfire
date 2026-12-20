package repository_test

import (
	"errors"
	"fmt"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
)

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

	if all, err := store.List(ctx); err != nil || len(all) != 32 || all[0].Manifest.ID != extra.Manifest.ID {
		t.Fatal("upgrade or removal lost inventory", len(all), err)
	}
}
