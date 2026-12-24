package service

import (
	"context"
	"time"

	core "campfire/internal/campfire/integrations"
	"campfire/internal/shared/model"
)

// IntegrationCard reads saved public metadata and already-collected runtime
// data. Building or previewing a card never contacts Spark or Discord.
func (s *ServerLifecycleService) IntegrationCard(ctx context.Context, id string, settings core.CardSettings) (core.LiveCard, error) {
	if err := settings.Validate(); err != nil {
		return core.LiveCard{}, err
	}

	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		return core.LiveCard{}, err
	}

	status, observed := s.cachedStatus(id, server.SparkID)
	expires := int64(0)

	if !observed.IsZero() {
		expires = observed.Add(runtimeStatusLifetime).Unix()
	}

	var game *model.GameState

	if s.History != nil && server.GameIntegration && status.State == model.RuntimeStateRunning {
		observations, err := s.cachedGameStates(ctx, []model.ResourceTarget{{ID: id, SparkID: server.SparkID}})
		if err != nil {
			return core.LiveCard{}, err
		}

		var gameExpires int64

		game, gameExpires = observations[0].current(time.Now().Unix())
		if game != nil {
			expires = min(expires, gameExpires)
		}
	}

	var labels model.GameFieldLabels
	if s.gameState != nil {
		labels, err = s.gameState.StateLabels(ctx, id)
		if err != nil {
			return core.LiveCard{}, err
		}
	}

	card := core.BuildServerCard(server, status.State, game, settings, labels)
	card.ExpiresAt = expires

	return card, nil
}
