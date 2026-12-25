package integrations

import (
	"errors"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/serverevents"
	fixture "campfire/internal/devfixture/integrations"
	"campfire/internal/shared/model"
)

func TestIndependentServerDestinationsScopeRoutingHistoryAndRemoval(t *testing.T) {
	db, secrets, setup := discordService(t, fixture.DiscordHandler())
	seedIntegrationServers(t, db)

	ctx, grants := t.Context(), accessperm.All()
	if _, err := setup.Save(ctx, testPrincipal(true), DiscordIntegrationInput{Enabled: true, GuildID: "200", Token: fixture.DiscordToken}); err != nil {
		t.Fatal(err)
	}

	public, err := setup.SaveServerSettings(ctx, "first", "", grants, ServerIntegrationInput{Enabled: true, ChannelID: "400", Subscriptions: []serverevents.Subscription{{Category: serverevents.GameEvents, Rules: []serverevents.EventRule{{Type: "game.announcement"}, {Type: "player.joined", Fields: map[string]string{"player": "doug"}}}}}, Card: core.CardSettings{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}

	admin, err := setup.SaveServerSettings(ctx, "first", "", grants, ServerIntegrationInput{Enabled: true, ChannelID: "402", Subscriptions: []serverevents.Subscription{{Category: serverevents.BackupEvents}}})
	if err != nil || admin.ID == public.ID {
		t.Fatal(admin, err)
	}

	if _, err := setup.SaveServerSettings(ctx, "first", "", grants, public.ServerIntegrationInput); !errors.Is(err, repository.ErrIntegrationConflict) {
		t.Fatal("duplicate channel accepted", err)
	}

	store := repository.NewIntegrationRepository(db.ORM())
	for _, event := range []serverevents.Event{
		{ID: "game:announcement", ServerID: "first", Category: serverevents.GameEvents, Type: "game.announcement", Title: "Announcement", OccurredAt: time.Now().Unix()},
		{ID: "game:doug", ServerID: "first", Category: serverevents.GameEvents, Type: "player.joined", Title: "Doug joined", Data: map[string]any{"player": "Doug"}, OccurredAt: time.Now().Unix()},
		{ID: "game:alex", ServerID: "first", Category: serverevents.GameEvents, Type: "player.joined", Title: "Alex joined", Data: map[string]any{"player": "Alex"}, OccurredAt: time.Now().Unix()},
		{ID: "operation:backup", ServerID: "first", Category: serverevents.BackupEvents, Type: "backup.succeeded", Title: "Backup complete", OccurredAt: time.Now().Unix()},
	} {
		if err := store.RouteEvent(ctx, event, time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	request := pagination.Request{Page: 1, Size: 1}

	publicMessages, err := setup.ServerMessagePage(ctx, "first", public.ID, grants, "", request)
	if err != nil || publicMessages.Pagination.TotalItems != 2 || len(publicMessages.Items) != 1 || publicMessages.Items[0].Title != "Doug joined" {
		t.Fatal("public rules or destination isolation failed", publicMessages, err)
	}

	older, err := setup.ServerMessagePage(ctx, "first", public.ID, grants, "", pagination.Request{Page: 2, Size: 1})
	if err != nil || len(older.Items) != 1 || older.Items[0].Title != "Announcement" {
		t.Fatal("public history lost older message", older, err)
	}

	restricted := []model.PermissionID{accessperm.ServerView, accessperm.ServerConfigure}

	hidden, err := setup.ServerMessagePage(ctx, "first", admin.ID, restricted, "", request)
	if err != nil || len(hidden.Items) != 0 || hidden.Pagination.TotalItems != 0 {
		t.Fatal("backup history exposed without backup access", hidden, err)
	}

	adminMessages, err := setup.ServerMessagePage(ctx, "first", admin.ID, grants, "", request)
	if err != nil || adminMessages.Pagination.TotalItems != 1 || len(adminMessages.Items) != 1 || adminMessages.Items[0].Title != "Backup complete" {
		t.Fatal("admin history crossed destinations", adminMessages, err)
	}

	if _, err := setup.ServerSettings(ctx, "second", public.ID, grants); !errors.Is(err, repository.ErrIntegrationNotFound) {
		t.Fatal("settings crossed servers", err)
	}

	if _, err := setup.SaveServerSettings(ctx, "second", public.ID, grants, public.ServerIntegrationInput); !errors.Is(err, repository.ErrIntegrationNotFound) {
		t.Fatal("edit crossed servers", err)
	}

	if err := setup.RemoveServerIntegration(ctx, "second", public.ID, grants); !errors.Is(err, repository.ErrIntegrationNotFound) {
		t.Fatal("removal crossed servers", err)
	}

	if err := setup.RemoveServerIntegration(ctx, "first", admin.ID, grants); err != nil {
		t.Fatal(err)
	}

	list, err := setup.ListServerIntegrations(ctx, "first", grants)
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != public.ID || !list.Items[0].Card.Enabled {
		t.Fatal("removal affected another destination", list, err)
	}

	var rows []database.IntegrationMessage
	if err := db.ORM().Where("binding_id = ?", admin.ID).Find(&rows).Error; err != nil || len(rows) != 0 {
		t.Fatal("removed destination retained queued work", err)
	}

	connections, err := store.ListConnections(ctx)
	if err != nil || len(connections) != 1 {
		t.Fatal(connections, err)
	}

	if _, err := secrets.Get(connections[0].CredentialRef); err != nil {
		t.Fatal("destination removal retired the shared token", err)
	}
}
