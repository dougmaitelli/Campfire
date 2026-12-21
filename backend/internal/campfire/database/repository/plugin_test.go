package repository_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/serverevents"
	"campfire/internal/shared/model"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func installPlugin(t *testing.T, store *repository.PluginRepository, id string, servers ...string) plugins.Installation {
	t.Helper()

	item := plugins.Installation{
		Manifest:   plugins.Manifest{ID: id, Version: "1.0.0", Permissions: []string{"events.game", "storage", "http"}, Network: plugins.Network{Hosts: []string{"example.org"}}},
		Generation: "initial", Digest: "original", ModuleDigest: "original wasm", State: "installed", ServerIDs: servers,
		Settings: map[string]string{"channel": "public"}, Secrets: map[string]string{"password": "ref:first"},
	}
	if err := store.Create(t.Context(), item); err != nil {
		t.Fatal(err)
	}

	return item
}

func savePlugin(t *testing.T, store *repository.PluginRepository, item plugins.Installation, state plugins.InstallationState) plugins.Installation {
	t.Helper()

	previous := item.Generation

	item.Generation, item.State = item.Generation+"+", state
	if _, err := store.Save(t.Context(), &item, previous); err != nil {
		t.Fatal(err)
	}

	return item
}

func gameFact(server, id string) events.GameEventRecorded {
	return events.GameEventRecorded{ServerID: server, RecordID: 1, Event: model.GameEvent{
		ID: id, Type: "player.joined", Title: "Joined", OccurredAt: time.Now(), Data: map[string]any{"state": "ready", "player": "Alex"},
	}}
}

func publishPluginEvent(t *testing.T, db *database.Database, fact events.Event) {
	t.Helper()

	if _, err := repository.NewEventPublisher(db.ORM(), false).Publish(t.Context(), fact, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func pluginActivity(t *testing.T, store *repository.PluginRepository, id string) []plugins.Run {
	t.Helper()

	page, err := store.Activity(t.Context(), id, pagination.Request{Page: 1, Size: 20})
	if err != nil {
		t.Fatal(err)
	}

	return page.Items
}

func claimPlugin(t *testing.T, store *repository.PluginRepository) plugins.Work {
	t.Helper()

	work, progressed, err := store.Claim(t.Context())
	if err != nil || !progressed || work == nil {
		t.Fatal("no plugin work", err)
	}

	return *work
}

func TestPluginPageProjection(t *testing.T) {
	db, _, _ := integrationStore(t)
	store := repository.NewPluginRepository(db.ORM())
	ctx := t.Context()
	item := plugins.Installation{
		Manifest: plugins.Manifest{
			ID: "club.pages", Name: `Club \u0000`, Version: "1.0.0", Permissions: []string{"events.game", plugins.PermissionPages},
		},
		Generation: "initial", Digest: "original", ModuleDigest: "wasm", State: plugins.Installed,
	}
	item.Manifest.Pages = []plugins.Page{
		{ID: "welcome", Name: `Welcome "home"`, Location: "sidebar", Entry: "ui/home.html"},
		{ID: "party", Name: "Party", Location: "server", Entry: "ui/party.html"},
		{ID: "about", Name: "About", Location: "sidebar", Entry: "ui/about.html"},
	}
	// Simulate a subscription saved before NUL validation was introduced.
	item.Manifest.Subscriptions = []serverevents.Subscription{{
		Category: serverevents.GameEvents,
		Rules:    []serverevents.EventRule{{Fields: map[string]string{"team": "a\x00b"}}},
	}}
	if err := store.Create(ctx, item); err != nil {
		t.Fatal(err)
	}

	withoutApproval := item
	withoutApproval.Manifest.ID = "club.unapproved"
	withoutApproval.Manifest.Permissions = []string{"events.game"}

	if err := store.Create(ctx, withoutApproval); err != nil {
		t.Fatal(err)
	}

	savePlugin(t, store, withoutApproval, plugins.Enabled)
	savePlugin(t, store, installPlugin(t, store, "club.other"), plugins.Enabled)
	item = savePlugin(t, store, item, plugins.Enabled)

	pages, err := store.Pages(ctx, "", 1)
	if err != nil || len(pages) != 2 || pages[0].ID != "welcome" || pages[1].ID != "about" ||
		pages[0].Name != item.Manifest.Pages[0].Name || pages[0].PluginName != item.Manifest.Name ||
		pages[0].Revision != item.Generation || pages[0].PluginID != item.Manifest.ID || pages[0].Location != "sidebar" {
		t.Fatal("incorrect navigation projection", pages, err)
	}

	savePlugin(t, store, item, plugins.Disabled)

	if pages, err := store.Pages(ctx, "", 1); err != nil || len(pages) != 0 {
		t.Fatal("returned pages without approval", pages, err)
	}
}

func TestPluginInventoryWithLegacyNullFilter(t *testing.T) {
	db, _, _ := integrationStore(t)
	store := repository.NewPluginRepository(db.ORM())
	ctx := t.Context()

	// Seed an installation that predates the package admission check.
	legacy := plugins.Installation{
		Manifest: plugins.Manifest{
			ID: "community.legacy", Name: `Legacy \u0000`, Version: "1.2.3",
			Permissions: []string{"events.game"},
			Subscriptions: []serverevents.Subscription{{
				Category: serverevents.GameEvents,
				Rules:    []serverevents.EventRule{{Fields: map[string]string{"team": "bl\x00ue"}}},
			}},
		},
		Generation: "initial", Digest: "legacy", ModuleDigest: "wasm", State: plugins.Installed,
	}
	if err := store.Create(ctx, legacy); err != nil {
		t.Fatal(err)
	}

	other := installPlugin(t, store, "community.other", "first")

	items, err := store.List(ctx)
	if err != nil || len(items) != 2 || items[0].ID != legacy.Manifest.ID || items[0].Name != legacy.Manifest.Name ||
		items[0].Version != legacy.Manifest.Version || items[1].ID != other.Manifest.ID || items[1].ServerCount != 1 {
		t.Fatal("legacy subscription broke plugin inventory", items, err)
	}

	got, err := store.Get(ctx, legacy.Manifest.ID)
	if err != nil || got.Manifest.Subscriptions[0].Rules[0].Fields["team"] != "bl\x00ue" {
		t.Fatal("inventory changed the stored manifest", got.Manifest, err)
	}
}

func TestPluginReadSnapshotDuringScopeChange(t *testing.T) {
	db, _, source := integrationStore(t)
	writer := repository.NewPluginRepository(db.ORM())
	first := installPlugin(t, writer, "community.test", "first")
	reader := db.ORM()

	if reader.Name() == "sqlite" {
		// A deferred WAL reader permits a concurrent commit between queries.
		var err error

		reader, err = gorm.Open(sqlite.Open(source))
		if err != nil {
			t.Fatal(err)
		}

		pool, err := reader.DB()
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = pool.Close() })
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	store := repository.NewPluginRepository(reader)

	items, err := store.List(ctx)
	if err != nil || len(items) != 1 || items[0].Revision != first.Generation || items[0].ServerCount != 1 {
		t.Fatal("incorrect initial scope summary", items, err)
	}

	changed := false

	if err := reader.Callback().Query().Before("gorm:query").Register("test:replace-plugin-scope", func(tx *gorm.DB) {
		if changed || tx.Statement.Table != "plugin_grants" {
			return
		}

		changed = true
		next := first
		next.Generation = "second"
		next.ServerIDs = []string{"second", "first"}
		next.Settings = map[string]string{"channel": "new"}
		_, err := writer.Save(ctx, &next, first.Generation)
		_ = tx.AddError(err)
	}); err != nil {
		t.Fatal(err)
	}

	got, err := store.Get(ctx, first.Manifest.ID)
	if err != nil || !changed || got.Generation != first.Generation || got.Settings["channel"] != "public" || !slices.Equal(got.ServerIDs, first.ServerIDs) {
		t.Fatal("mixed plugin revisions during read", got, err)
	}

	items, err = store.List(ctx)
	if err != nil || len(items) != 1 || items[0].Revision != "second" || items[0].ServerCount != 2 {
		t.Fatal("summary missed committed scope", items, err)
	}

	got, err = store.Get(ctx, first.Manifest.ID)
	if err != nil || got.Generation != items[0].Revision || got.Settings["channel"] != "new" || !slices.Equal(got.ServerIDs, []string{"second", "first"}) {
		t.Fatal("next read missed committed scope", got, err)
	}
}

func TestPluginPackageScopeCASAndRemoval(t *testing.T) {
	db, _, _ := integrationStore(t)
	store, ctx := repository.NewPluginRepository(db.ORM()), t.Context()
	item := installPlugin(t, store, "community.test", "second", "first")
	bad := item

	bad.Generation, bad.ServerIDs = "invalid", []string{"unknown"}
	if _, err := store.Save(ctx, &bad, item.Generation); !errors.Is(err, plugins.ErrScope) {
		t.Fatal("unknown scope accepted", err)
	}

	if err := db.ORM().Model(&database.Server{}).Where("id = ?", "second").Update("deletion_pending", true).Error; err != nil {
		t.Fatal(err)
	}

	bad.State, bad.ServerIDs = "enabled", item.ServerIDs
	if _, err := store.Save(ctx, &bad, item.Generation); !errors.Is(err, plugins.ErrScope) {
		t.Fatal("approved a deleting server", err)
	}

	updated := item
	updated.Manifest.Version, updated.Digest, updated.Generation = "2.0.0", "replacement", "new"

	updated.Manifest.Permissions = []string{"events.game"}
	updated.ModuleDigest = "replacement wasm"

	if _, err := store.Save(ctx, &updated, item.Generation); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Save(ctx, &bad, item.Generation); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("stale edit overwrote replacement", err)
	}

	got, err := store.Get(ctx, item.Manifest.ID)
	if err != nil || !slices.Equal(got.ServerIDs, item.ServerIDs) || !slices.Equal(got.PreviousManifest.Permissions, item.Manifest.Permissions) || !slices.Equal(got.PreviousManifest.Network.Hosts, item.Manifest.Network.Hosts) || got.Secrets["password"] != "ref:first" {
		t.Fatal("package replacement lost scope or authorization metadata", got, err)
	}

	if got.ModuleDigest != updated.ModuleDigest || got.PreviousDigest != item.Digest || got.PreviousModuleDigest != item.ModuleDigest || got.PreviousManifest.Version != item.Manifest.Version {
		t.Fatal("replacement lost package identity", got)
	}

	item.Generation = "restored"
	if _, err := store.Save(ctx, &item, updated.Generation); err != nil {
		t.Fatal(err)
	}

	got, err = store.Get(ctx, item.Manifest.ID)
	if err != nil || got.Digest != item.Digest || got.ModuleDigest != item.ModuleDigest || got.PreviousDigest != updated.Digest || got.PreviousModuleDigest != updated.ModuleDigest {
		t.Fatal("rollback did not swap both package identities", got, err)
	}

	item.ServerIDs = []string{"first"}
	item = savePlugin(t, store, item, "disabled")

	item = savePlugin(t, store, item, "enabled")
	if err := store.Remove(ctx, item.Manifest.ID, item.Generation); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("removed live package", err)
	}

	publishPluginEvent(t, db, gameFact("first", "one"))

	work := claimPlugin(t, store)
	if err := store.PutValue(ctx, work, "key", []byte("value")); err != nil {
		t.Fatal(err)
	}

	item = savePlugin(t, store, item, "disabled")
	if err := store.Remove(ctx, item.Manifest.ID, item.Generation); err != nil {
		t.Fatal(err)
	}

	for _, row := range []any{&database.Plugin{}, &database.PluginGrant{}, &database.PluginRun{}, &database.PluginValue{}} {
		var count int64
		if err := db.ORM().Model(row).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("plugin removal leaked %T: %d %v", row, count, err)
		}
	}
}

func TestPluginPublisherTransactionFiltersAndIdentity(t *testing.T) {
	db, _, _ := integrationStore(t)
	store, ctx := repository.NewPluginRepository(db.ORM()), t.Context()
	item := installPlugin(t, store, "community.test", "first", "second")
	publishPluginEvent(t, db, gameFact("first", "disabled"))

	item.Manifest.Subscriptions = []serverevents.Subscription{{Category: serverevents.GameEvents, Rules: []serverevents.EventRule{{Type: "player.joined", Fields: map[string]string{"player": "alex"}}}}}

	item.Manifest.Version, item.Digest, item.Generation = "1.1.0", "filtered", "filter"
	if _, err := store.Save(ctx, &item, "initial"); err != nil {
		t.Fatal(err)
	}

	savePlugin(t, store, item, "enabled")
	firstOnly := installPlugin(t, store, "community.other", "first")
	savePlugin(t, store, firstOnly, "enabled")

	fact := gameFact("first", "same")

	abort := errors.New("source aborted")
	if err := database.Transaction(db.ORM(), func(tx *gorm.DB) error {
		if _, err := repository.NewEventPublisher(tx, false).Publish(ctx, fact, time.Now()); err != nil {
			return err
		}

		return abort
	}); !errors.Is(err, abort) {
		t.Fatal(err)
	}

	if got := pluginActivity(t, store, item.Manifest.ID); len(got) != 0 {
		t.Fatal("disabled or rolled-back publication escaped", got)
	}

	publishPluginEvent(t, db, fact)
	publishPluginEvent(t, db, fact)
	publishPluginEvent(t, db, gameFact("second", "same"))
	unmatched := gameFact("second", "other")
	unmatched.Event.Data["player"] = "Steve"
	publishPluginEvent(t, db, unmatched)
	publishPluginEvent(t, db, events.PowerStateChanged{ServerID: "first", Previous: model.RuntimeStateRunning, Current: model.RuntimeStateStopped})
	publishPluginEvent(t, db, events.GameMediaRecorded{GameEventRecorded: fact, Media: model.GameMedia{ID: "image", Name: "photo.png", ContentType: "image/png", Size: 12}})

	got := pluginActivity(t, store, item.Manifest.ID)
	if len(got) != 2 || got[0].ServerID != "second" || got[1].ServerID != "first" || got[0].EventID != got[1].EventID {
		t.Fatal("missed filters, deduplication or isolated identities", got)
	}

	if other := pluginActivity(t, store, firstOnly.Manifest.ID); len(other) != 1 || other[0].ServerID != "first" {
		t.Fatal("scope or permission leak", other)
	}
}

func TestPluginGameEventIdentitySurvivesRetryButNotProducerIDReuse(t *testing.T) {
	db, _ := resourceHistoryStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "game"), "enabled")
	history := repository.NewGameEventRepository(db.ORM())
	now := time.Now()
	event := gameEvent(0, now)

	record := func(at time.Time) {
		t.Helper()

		if err := history.Append(ctx, "node", "game", event, at, time.Hour, 100); err != nil {
			t.Fatal(err)
		}
	}

	record(now.Add(-2 * time.Hour))
	record(now.Add(-2 * time.Hour))

	first := claimPlugin(t, store)
	if _, err := store.Finish(ctx, first, repository.PluginResult{State: plugins.RunFailed, Message: "failure"}); err != nil {
		t.Fatal(err)
	}

	if err := store.Retry(ctx, item.Manifest.ID, first.ID, first.Revision); err != nil {
		t.Fatal(err)
	}

	retry := claimPlugin(t, store)
	if retry.ID != first.ID || retry.EventID != first.EventID {
		t.Fatal("retry changed the event identity", retry)
	}

	if _, err := store.Finish(ctx, retry, repository.PluginResult{State: plugins.RunDelivered}); err != nil {
		t.Fatal(err)
	}

	if err := history.Prune(ctx, now.Add(-time.Hour).Unix(), 100); err != nil {
		t.Fatal(err)
	}

	record(now)

	second := claimPlugin(t, store)
	if second.EventID == first.EventID || second.ID == first.ID || len(pluginActivity(t, store, item.Manifest.ID)) != 2 {
		t.Fatal("new occurrence was confused with the retained delivery", first, second)
	}
}

func TestPluginBatchDuplicatePreservesFullHistory(t *testing.T) {
	db, _, _ := integrationStore(t)
	store := repository.NewPluginRepository(db.ORM())
	first := savePlugin(t, store, installPlugin(t, store, "community.first", "first"), "enabled")
	fact := gameFact("first", "shared")
	publishPluginEvent(t, db, fact)

	second := savePlugin(t, store, installPlugin(t, store, "community.second", "first"), "enabled")
	third := savePlugin(t, store, installPlugin(t, store, "community.third", "first"), "enabled")

	for _, item := range []plugins.Installation{first, second, third} {
		count := 1024
		if item.Manifest.ID == first.Manifest.ID {
			count-- // The first plugin has already received this event.
		}

		rows := make([]database.PluginRun, count)
		for i := range rows {
			rows[i] = database.PluginRun{PluginID: item.Manifest.ID, Generation: item.Generation, ServerID: "first", EventID: fmt.Sprint(i), State: "delivered"}
		}

		if err := db.ORM().CreateInBatches(&rows, 50).Error; err != nil {
			t.Fatal(err)
		}
	}

	publishPluginEvent(t, db, fact)

	page, err := store.Activity(t.Context(), first.Manifest.ID, pagination.Request{Page: 1, Size: 1})
	if err != nil || page.Pagination.TotalItems != 1024 || page.Items[0].EventID != "1022" {
		t.Fatal("duplicate evicted existing activity", page, err)
	}

	for _, id := range []string{second.Manifest.ID, third.Manifest.ID} {
		page, err := store.Activity(t.Context(), id, pagination.Request{Page: 1, Size: 1})
		if err != nil || page.Pagination.TotalItems > 1024 || page.Items[0].State != "pending" {
			t.Fatal("new subscriber missed the event or exceeded its history limit", id, page, err)
		}
	}
}

func TestPluginRecentFailureSurvivesHistoryTrim(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first"), "enabled")
	publishPluginEvent(t, db, gameFact("first", "interrupted"))

	work := claimPlugin(t, store)
	if err := store.BeforeSend(ctx, work); err != nil {
		t.Fatal(err)
	}

	rows := make([]database.PluginRun, 1023)
	for i := range rows {
		rows[i] = database.PluginRun{PluginID: item.Manifest.ID, ServerID: "first", EventID: fmt.Sprint(i), State: "delivered", UpdatedAt: 1}
	}

	if err := db.ORM().CreateInBatches(&rows, 50).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
		t.Fatal(err)
	}

	publishPluginEvent(t, db, gameFact("first", "next"))

	if err := store.Retry(ctx, work.PluginID, work.ID, work.Revision); err != nil {
		t.Fatal("history pruning lost a recent retryable failure", err)
	}
}

func TestPluginBackpressureAndHistoryArePerInstallation(t *testing.T) {
	db, _, _ := integrationStore(t)
	store := repository.NewPluginRepository(db.ORM())
	full := savePlugin(t, store, installPlugin(t, store, "community.full", "first"), "enabled")
	free := savePlugin(t, store, installPlugin(t, store, "community.free", "first"), "enabled")

	rows := make([]database.PluginRun, 1024)
	for i := range rows {
		rows[i] = database.PluginRun{PluginID: full.Manifest.ID, Generation: full.Generation, ServerID: "first", EventID: fmt.Sprint(i), State: "delivered"}
		if i < 256 {
			rows[i].State = plugins.RunPending
		}
	}

	// A stale send occupies one slot until recovery records its failure.
	rows[1].State = plugins.RunSending

	if err := db.ORM().CreateInBatches(&rows, 50).Error; err != nil {
		t.Fatal(err)
	}

	publishPluginEvent(t, db, gameFact("first", "overload"))

	if got := pluginActivity(t, store, full.Manifest.ID); got[0].State != "delivered" {
		t.Fatal("overflow displaced active work", got[0])
	}

	if len(pluginActivity(t, store, free.Manifest.ID)) != 1 || len(outgoingEvents(t, db)) != 1 {
		t.Fatal("an overloaded plugin blocked other consumers")
	}

	if got, progressed, err := store.Claim(t.Context()); err != nil || !progressed || got != nil {
		t.Fatal("stale send was not retired", got, err)
	}

	publishPluginEvent(t, db, gameFact("first", "capacity"))

	page, err := store.Activity(t.Context(), full.Manifest.ID, pagination.Request{Page: 1, Size: 1})
	if err != nil || page.Pagination.TotalItems > 1024 || page.Items[0].State != "pending" {
		t.Fatal("history did not reclaim terminal work", page, err)
	}

	var oldest database.PluginRun
	if err := db.ORM().Take(&oldest, rows[0].ID).Error; err != nil || oldest.State != plugins.RunPending {
		t.Fatal("oldest pending run was pruned", err)
	}
}
