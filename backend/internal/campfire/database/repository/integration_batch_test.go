package repository_test

import (
	"errors"
	"testing"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/integrations"
	"campfire/internal/campfire/permissions"
	"campfire/internal/campfire/secretstore"
	setup "campfire/internal/campfire/service/integrations"
)

// The repository suite runs against SQLite and PostgreSQL in CI. Exercise the
// service transaction here so destination swaps cover both unique-index engines.
func TestIntegrationBatchChannelSwapOnDatabase(t *testing.T) {
	db, store, _ := integrationStore(t)
	ctx := t.Context()

	first, err := store.GetBinding(ctx, "binding")
	if err != nil {
		t.Fatal(err)
	}

	first.Enabled = false

	first.DestinationID = "400"
	if err := store.UpdateBinding(ctx, first); err != nil {
		t.Fatal(err)
	}

	second := first
	second.ID = "second-destination"

	second.DestinationID = "402"
	if err := store.CreateBinding(ctx, second); err != nil {
		t.Fatal(err)
	}

	ref := integrations.MessageReference{DestinationID: "400", ID: "old-card"}
	if err := seedIntegrationCardReference(ctx, db, first.ID, ref); err != nil {
		t.Fatal(err)
	}

	secondRef := integrations.MessageReference{DestinationID: "402", ID: "other-card"}
	if err := seedIntegrationCardReference(ctx, db, second.ID, secondRef); err != nil {
		t.Fatal(err)
	}

	service := setup.NewDiscordIntegrationService(db.ORM(), secretstore.Store{}, nil)

	changes := setup.ServerIntegrationChanges{Upserts: []setup.ServerIntegrationChange{
		{ID: first.ID, Settings: setup.ServerIntegrationInput{IntegrationID: first.IntegrationID, ChannelID: "402"}},
		{ID: second.ID, Settings: setup.ServerIntegrationInput{IntegrationID: first.IntegrationID, ChannelID: "400"}},
	}}
	assertBinding := func(id, destination string, card integrations.MessageReference) {
		t.Helper()

		binding, err := store.GetBinding(ctx, id)
		if err != nil || binding.DestinationID != destination || binding.StatusMessage != card {
			t.Fatalf("binding %s: want channel %s and card %v, got %v, %v", id, destination, card, binding, err)
		}
	}

	// Fail after both moves, then retry the swap without the conflicting create.
	conflict := setup.ServerIntegrationChanges{Upserts: append(changes.Upserts, setup.ServerIntegrationChange{
		ID: "duplicate-channel", Settings: changes.Upserts[0].Settings,
	})}
	if _, err := service.SaveServerIntegrationChanges(ctx, first.ServerID, permissions.All(), conflict); !errors.Is(err, repository.ErrIntegrationConflict) {
		t.Fatal("expected channel conflict after swap", err)
	}

	assertBinding(first.ID, "400", ref)
	assertBinding(second.ID, "402", secondRef)

	for range 2 {
		if _, err := service.SaveServerIntegrationChanges(ctx, first.ServerID, permissions.All(), changes); err != nil {
			t.Fatal(err)
		}

		assertBinding(first.ID, "402", ref)
		assertBinding(second.ID, "400", secondRef)
	}
}
