package repository

import (
	"context"
	"encoding/json"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/serverevents"

	"gorm.io/gorm"
)

func (*EventPublisher) integrationMessages(tx *gorm.DB, pub *publication) (bool, error) {
	if pub.server == nil {
		return false, nil
	}

	return true, routeIntegrationEvent(tx, *pub.server, pub.at)
}

// RouteEvent routes a standalone snapshot only to integration bindings.
func (r *IntegrationRepository) RouteEvent(ctx context.Context, event serverevents.Event, now time.Time) error {
	if err := event.Validate(); err != nil {
		return err
	}

	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return routeIntegrationEvent(tx, event, now)
	})
}

// Match a validated snapshot inside the caller's transaction. Encode it once,
// and only if a binding needs an outgoing message.
func routeIntegrationEvent(tx *gorm.DB, event serverevents.Event, now time.Time) error {
	var bindings []database.ServerIntegration
	if err := tx.Joins("JOIN integrations ON integrations.id = server_integrations.integration_id").
		Where("server_integrations.server_id = ? AND server_integrations.enabled = ? AND integrations.enabled = ?", event.ServerID, true, true).
		Find(&bindings).Error; err != nil {
		return err
	}

	store := NewIntegrationRepository(tx)

	var payload []byte

	for _, binding := range bindings {
		if !event.MatchesAny(binding.Subscriptions) {
			continue
		}

		if payload == nil {
			var err error

			payload, err = json.Marshal(event)
			if err != nil {
				return err
			}
		}

		if _, err := store.EnqueueMessage(tx.Statement.Context, binding.ID, event.ID, event.Category, payload, now); err != nil {
			return err
		}
	}

	return nil
}
