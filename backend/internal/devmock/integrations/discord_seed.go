//go:build !production

package integrations

import (
	"context"
	"time"

	"campfire/internal/campfire/database/repository"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/permissions"
	"campfire/internal/campfire/secretstore"
	"campfire/internal/campfire/serverevents"
	service "campfire/internal/campfire/service/integrations"
	fixture "campfire/internal/devfixture/integrations"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

type mockAdministrator struct{}

func (mockAdministrator) CanManageIntegrations() bool { return true }

// Seed exercises normal setup and credential storage against the fake provider.
func (d *Discord) Seed(ctx context.Context, db *gorm.DB, secretsDirectory string) error {
	setup := service.NewDiscordIntegrationService(db, secretstore.Store{Directory: secretsDirectory}, d.Client())

	status, err := setup.Status(ctx, mockAdministrator{})
	if err != nil || status.Configured {
		return err
	}

	if _, err := setup.Save(ctx, mockAdministrator{}, service.DiscordIntegrationInput{Enabled: true, GuildID: "200", Token: fixture.DiscordToken}); err != nil {
		return err
	}

	_, err = setup.SaveServerSettings(ctx, "survival", "", []model.PermissionID{permissions.ServerView, permissions.ServerConfigure}, service.ServerIntegrationInput{
		Enabled: true, ChannelID: "400",
		Subscriptions: []serverevents.Subscription{{Category: serverevents.GameEvents}, {Category: serverevents.PowerEvents}},
		Card:          core.CardSettings{Enabled: true, Fields: []string{"players", "capacity"}},
	})
	if err != nil {
		return err
	}
	// Seed through the normal source/outbox transaction so Activity can show
	// a retained event together with its outgoing notification immediately.
	server, err := repository.NewServerRepository(db).Get(ctx, "survival")
	if err != nil {
		return err
	}

	now := time.Now()

	return repository.NewGameEventRepository(db).Append(ctx, server.SparkID, server.ID, model.GameEvent{
		ID: "mock-discord-welcome", Type: "game.announcement", Title: "The village gates are open",
		OccurredAt: now, Data: map[string]any{"message": "Welcome back, adventurers!"},
	}, now, limits.DefaultGameEventRetention, limits.DefaultGameEventLimit)
}
