package repository_test

import (
	"errors"
	"testing"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
)

func installUpdatablePlugin(t *testing.T, store *repository.PluginRepository) plugins.Installation {
	t.Helper()

	item := plugins.Installation{
		Manifest: plugins.Manifest{
			ID: "club.relay", Version: "1.0.0", UpdateURL: "https://example.org/relay.zip",
			Permissions: []string{"events.game"},
		},
		Generation: "initial", Digest: "original", ModuleDigest: "wasm", State: plugins.Installed,
		ServerIDs: []string{"first"}, UpdatedAt: 42,
	}
	if err := store.Create(t.Context(), item); err != nil {
		t.Fatal(err)
	}

	return item
}

func TestPluginUpdateChecksAreIndependentOfInstallation(t *testing.T) {
	db, _, _ := integrationStore(t)
	store, ctx := repository.NewPluginRepository(db.ORM()), t.Context()
	item := installUpdatablePlugin(t, store)
	id := item.Manifest.ID
	other := installPlugin(t, store, "club.local")

	inventory, err := store.List(ctx)
	if err != nil || len(inventory) != 2 || inventory[0].HasUpdateURL || !inventory[1].HasUpdateURL || inventory[1].ID != id {
		t.Fatal("inventory did not distinguish local and updatable plugins", inventory, err)
	}

	if _, err := store.SetUpdateChecks(ctx, other.Manifest.ID, other.Generation, true); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("allowed discovery without a source", err)
	}

	source, err := store.UpdateSource(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	// An administrator opts in while a manual check is still in flight.
	if _, err := store.SetUpdateChecks(ctx, id, item.Generation, true); err != nil {
		t.Fatal(err)
	}

	source.CheckedAt, source.Available, source.Version, source.Digest = 100, true, "2.0.0", "candidate"
	want := source.UpdateStatus
	want.Automatic = true

	if got, err := store.SaveUpdate(ctx, source); err != nil || got != want {
		t.Fatal("check returned stale consent", got, err)
	}

	if got, err := store.ListUpdates(ctx); err != nil || len(got) != 1 || got[0] != want {
		t.Fatal("check lost consent or listed an installation without a source", got, err)
	}

	if got, err := store.Get(ctx, id); err != nil || got.Generation != item.Generation || got.Digest != item.Digest || got.State != item.State || got.UpdatedAt != item.UpdatedAt {
		t.Fatal("check changed the installation", got, err)
	}

	item.ApprovedBy = 7
	item = savePlugin(t, store, item, plugins.Enabled)
	item.Settings = map[string]string{"channel": "new"}
	item = savePlugin(t, store, item, plugins.Enabled)
	publishPluginEvent(t, db, gameFact("first", "join"))

	if _, err := store.Finish(ctx, claimPlugin(t, store), repository.PluginResult{State: plugins.RunFailed, Message: "guest failure"}); err != nil {
		t.Fatal(err)
	}

	want.Revision = item.Generation
	want.Automatic = false

	if got, err := store.SetUpdateChecks(ctx, id, item.Generation, false); err != nil || got != want {
		t.Fatal("lifecycle, configuration, execution or opt-out lost the candidate", got, err)
	}

	source.UpdateStatus = plugins.UpdateStatus{ID: id, Revision: item.Generation, CheckedAt: 200, Error: "plugin.request_failed"}
	if _, err := store.SaveUpdate(ctx, source); err != nil {
		t.Fatal(err)
	}

	if got, err := store.UpdateSource(ctx, id); err != nil || got.UpdateStatus != source.UpdateStatus {
		t.Fatal("failed check retained the previous candidate", got, err)
	}

	if got, err := store.Get(ctx, id); err != nil || got.ApprovedBy != item.ApprovedBy || got.State != plugins.Enabled || got.Settings["channel"] != "new" || got.Failures != 1 || got.Error != "guest failure" {
		t.Fatal("check overwrote approval, configuration or execution state", got, err)
	}
}

func TestPluginUpdateRejectsStaleResultsAndConsent(t *testing.T) {
	db, _, _ := integrationStore(t)
	store, ctx := repository.NewPluginRepository(db.ORM()), t.Context()
	item := installUpdatablePlugin(t, store)
	id := item.Manifest.ID

	source, err := store.UpdateSource(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	source.CheckedAt, source.InstalledDigest = 100, "different"
	if _, err := store.SaveUpdate(ctx, source); !errors.Is(err, plugins.ErrRevision) {
		t.Fatal("accepted check for different package", err)
	}

	source.InstalledDigest = item.Digest
	if err := store.Remove(ctx, id, item.Generation); err != nil {
		t.Fatal(err)
	}

	item.Generation = "reinstalled"
	if err := store.Create(ctx, item); err != nil {
		t.Fatal(err)
	}

	if _, err := store.SaveUpdate(ctx, source); !errors.Is(err, plugins.ErrRevision) {
		t.Fatal("check crossed an identical reinstall", err)
	}

	if _, err := store.SetUpdateChecks(ctx, id, source.Revision, true); !errors.Is(err, plugins.ErrRevision) {
		t.Fatal("consent crossed an identical reinstall", err)
	}

	if got, err := store.UpdateSource(ctx, id); err != nil || got.Automatic || got.CheckedAt != 0 {
		t.Fatal("stale write changed replacement", got, err)
	}
}

func TestPluginUpdateConsentFollowsExactPackageSource(t *testing.T) {
	db, _, _ := integrationStore(t)
	store, ctx := repository.NewPluginRepository(db.ORM()), t.Context()
	item := installUpdatablePlugin(t, store)
	id, originalURL := item.Manifest.ID, item.Manifest.UpdateURL

	for _, change := range []struct {
		version, digest, url string
		keepConsent          bool
	}{
		{"2.0.0", "second", originalURL, true},
		{"3.0.0", "third", originalURL + "?beta", false},
		// The rollback must use the stored URL, not the caller's copy.
		{"2.0.0", "second", originalURL + "?beta", false},
	} {
		if _, err := store.SetUpdateChecks(ctx, id, item.Generation, true); err != nil {
			t.Fatal(err)
		}

		source, err := store.UpdateSource(ctx, id)
		if err != nil {
			t.Fatal(err)
		}

		source.CheckedAt, source.Available, source.Version, source.Digest = 100, true, "4.0.0", "candidate"
		if _, err := store.SaveUpdate(ctx, source); err != nil {
			t.Fatal(err)
		}

		item.Manifest.Version, item.Digest, item.Manifest.UpdateURL = change.version, change.digest, change.url
		item = savePlugin(t, store, item, plugins.Installed)
		want := plugins.UpdateStatus{ID: id, Revision: item.Generation, Automatic: change.keepConsent}

		if got, err := store.UpdateSource(ctx, id); err != nil || got.UpdateStatus != want || got.InstalledDigest != item.Digest {
			t.Fatal("package switch retained a stale result or misapplied consent", change, got, err)
		}
	}
}
