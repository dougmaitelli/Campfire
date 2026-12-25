package integrations

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync/atomic"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/permissions"
	"campfire/internal/campfire/serverevents"
	fixture "campfire/internal/devfixture/integrations"

	"gorm.io/gorm"
)

func bindingInput(value core.Binding) ServerIntegrationInput {
	return ServerIntegrationInput{IntegrationID: value.IntegrationID, Enabled: value.Enabled, ChannelID: value.DestinationID, Subscriptions: value.Subscriptions, Card: value.Card}
}

// The web editor validates the same changes with Discord unavailable.
func TestIntegrationBatchPublishingChanges(t *testing.T) {
	data, err := os.ReadFile("testdata/publishing_changes.json")
	if err != nil {
		t.Fatal(err)
	}

	var examples []struct {
		Name          string
		Before, After ServerIntegrationInput
		NeedsCheck    bool `json:"needs_check"`
	}
	if err := json.Unmarshal(data, &examples); err != nil {
		t.Fatal(err)
	}

	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			var offline, checked atomic.Bool

			remote := fixture.DiscordHandler()

			_, setup, _, id := deliveryService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if offline.Load() {
					checked.Store(true)
					w.WriteHeader(http.StatusServiceUnavailable)

					return
				}

				remote.ServeHTTP(w, r)
			}))
			if _, err := setup.SaveServerSettings(t.Context(), "first", id, permissions.All(), ex.Before); err != nil {
				t.Fatal(err)
			}

			offline.Store(true)

			_, err := setup.SaveServerSettings(t.Context(), "first", id, permissions.All(), ex.After)
			if checked.Load() != ex.NeedsCheck || (err != nil) != ex.NeedsCheck {
				t.Fatalf("checked Discord: %t, save error: %v, want live check: %t", checked.Load(), err, ex.NeedsCheck)
			}
		})
	}
}

func TestIntegrationBatchSwapsChannelsAndPreservesOldCardReferences(t *testing.T) {
	db, setup, store, firstID, _ := cardService(t, fixture.DiscordHandler())
	first := cardBinding(t, store, firstID)

	second, err := setup.SaveServerSettings(t.Context(), first.ServerID, "", permissions.All(), ServerIntegrationInput{Enabled: true, ChannelID: "402"})
	if err != nil {
		t.Fatal(err)
	}

	ref := core.MessageReference{DestinationID: "400", ID: "saved-card"}
	if err := seedIntegrationCardReference(t.Context(), db, firstID, ref); err != nil {
		t.Fatal(err)
	}

	a := bindingInput(first)
	a.ChannelID = "402"
	b := ServerIntegrationInput{Enabled: true, ChannelID: "400"}

	changes := ServerIntegrationChanges{Upserts: []ServerIntegrationChange{{ID: firstID, Settings: a}, {ID: second.ID, Settings: b}}}
	for range 2 {
		values, err := setup.SaveServerIntegrationChanges(t.Context(), first.ServerID, permissions.All(), changes)
		if err != nil || len(values) != 2 {
			t.Fatal(values, err)
		}

		if current := cardBinding(t, store, firstID); current.DestinationID != "402" || current.StatusMessage != ref {
			t.Fatal("swap lost old card ownership", current)
		}

		if current := cardBinding(t, store, second.ID); current.DestinationID != "400" {
			t.Fatal("swap did not move second entry", current)
		}
	}
}

func TestIntegrationBatchRetriesCommittedCreatesAndRemovals(t *testing.T) {
	_, setup, store, original := deliveryService(t, fixture.DiscordHandler())
	binding := cardBinding(t, store, original)

	changes := ServerIntegrationChanges{
		RemoveIDs: []string{original},
		Upserts:   []ServerIntegrationChange{{ID: "stable-created-one", Settings: ServerIntegrationInput{Enabled: true, ChannelID: "400"}}, {ID: "stable-created-two", Settings: ServerIntegrationInput{Enabled: true, ChannelID: "402"}}},
	}
	for range 2 {
		result, err := setup.SaveServerIntegrationChanges(t.Context(), binding.ServerID, permissions.All(), changes)
		if err != nil || len(result) != 2 {
			t.Fatal(result, err)
		}

		items, err := store.ListBindings(t.Context(), binding.ServerID)
		if err != nil || len(items) != 2 {
			t.Fatal("retry duplicated or lost entries", items, err)
		}

		if _, err := store.GetBinding(t.Context(), original); !errors.Is(err, repository.ErrIntegrationNotFound) {
			t.Fatal("removed entry survived", err)
		}
	}

	if err := setup.RemoveServerIntegration(t.Context(), binding.ServerID, original, permissions.All()); err != nil {
		t.Fatal("completed delete was not idempotent", err)
	}
}

func TestSingleDestinationUpdateDoesNotRecreateDeletedBinding(t *testing.T) {
	db, setup, store, id := deliveryService(t, fixture.DiscordHandler())
	ctx := t.Context()
	binding := cardBinding(t, store, id)
	input := bindingInput(binding)
	input.Enabled = false

	// Commit another operator's deletion just after the update reads its binding.
	deleted := false

	if err := db.ORM().Callback().Query().After("gorm:query").Register("delete-read-destination", func(tx *gorm.DB) {
		row, ok := tx.Statement.Dest.(*database.ServerIntegration)
		if !deleted && ok && row.ID == id {
			if err := store.DeleteBinding(ctx, id); err != nil {
				t.Fatal(err)
			}

			deleted = true
		}
	}); err != nil {
		t.Fatal(err)
	}

	// The in-flight update and a subsequent retry must both report not found.
	for range 2 {
		if _, err := setup.SaveServerSettings(ctx, binding.ServerID, id, permissions.All(), input); !errors.Is(err, repository.ErrIntegrationNotFound) {
			t.Fatalf("update of deleted binding: got %v, want not found", err)
		}

		if _, err := store.GetBinding(ctx, id); !errors.Is(err, repository.ErrIntegrationNotFound) {
			t.Fatalf("deleted binding after update: got %v, want not found", err)
		}
	}
}

func TestIntegrationBatchRollsBackRemovalsAndNewRowsWhenAChannelConflicts(t *testing.T) {
	db, setup, store, original := deliveryService(t, fixture.DiscordHandler())

	binding := cardBinding(t, store, original)
	if _, err := setup.SaveServerSettings(t.Context(), binding.ServerID, "", permissions.All(), ServerIntegrationInput{Enabled: true, ChannelID: "402"}); err != nil {
		t.Fatal(err)
	}

	messageID := queueNotification(t, db, store, original, "retain-on-rollback")

	_, err := setup.SaveServerIntegrationChanges(t.Context(), binding.ServerID, permissions.All(), ServerIntegrationChanges{
		RemoveIDs: []string{original}, Upserts: []ServerIntegrationChange{{ID: "conflicting-new-entry", Settings: ServerIntegrationInput{Enabled: true, ChannelID: "402"}}},
	})
	if !errors.Is(err, repository.ErrIntegrationConflict) {
		t.Fatal("channel conflict was not rejected", err)
	}

	if _, err := store.GetBinding(t.Context(), original); err != nil {
		t.Fatal("failed batch deleted an entry", err)
	}

	if _, err := readIntegrationMessage(t.Context(), db, messageID); err != nil {
		t.Fatal("failed batch deleted pending work", err)
	}

	if _, err := store.GetBinding(t.Context(), "conflicting-new-entry"); !errors.Is(err, repository.ErrIntegrationNotFound) {
		t.Fatal("failed batch left a new row", err)
	}
}

func TestIntegrationBatchPreservesServerAndSourceAuthorization(t *testing.T) {
	_, setup, store, id := deliveryService(t, fixture.DiscordHandler())
	binding := cardBinding(t, store, id)
	input := bindingInput(binding)

	changes := ServerIntegrationChanges{Upserts: []ServerIntegrationChange{{ID: id, Settings: input}}}
	if _, err := setup.SaveServerIntegrationChanges(t.Context(), binding.ServerID, nil, changes); !errors.Is(err, repository.ErrAccessDenied) {
		t.Fatal("batch bypassed configure permission", err)
	}

	if _, err := setup.SaveServerIntegrationChanges(t.Context(), "second", permissions.All(), changes); !errors.Is(err, repository.ErrIntegrationNotFound) {
		t.Fatal("batch crossed servers", err)
	}

	if _, err := setup.SaveServerIntegrationChanges(t.Context(), "second", permissions.All(), ServerIntegrationChanges{RemoveIDs: []string{id}}); !errors.Is(err, repository.ErrIntegrationNotFound) {
		t.Fatal("batch removal crossed servers", err)
	}

	changes.Upserts[0].Settings.Subscriptions = []serverevents.Subscription{{Category: serverevents.BackupEvents}}
	if _, err := setup.SaveServerIntegrationChanges(t.Context(), binding.ServerID, []permissions.ID{permissions.ServerView, permissions.ServerConfigure}, changes); !errors.Is(err, repository.ErrAccessDenied) {
		t.Fatal("batch bypassed source permission", err)
	}

	changes.Upserts[0].Settings = input

	changes.RemoveIDs = []string{id}
	if _, err := setup.SaveServerIntegrationChanges(t.Context(), binding.ServerID, permissions.All(), changes); !errors.Is(err, ErrIntegrationInput) {
		t.Fatal("overlapping operations were accepted", err)
	}
}
