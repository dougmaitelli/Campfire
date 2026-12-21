package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/serverevents"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// IntegrationClaim fences completion with both attempt number and lease expiry.
type IntegrationClaim struct {
	integrations.Message
	Connection integrations.Connection
	ServerID   string
	ServerName string
	Reconcile  bool
}

// destination can be a bound value or an internal column reference. Both idle
// checks and transactional claims gate the destination actually being mutated.
func integrationDeliveryGate(destination any, now time.Time) clause.Expr {
	busy := []notification.DeliveryState{integrations.MessageClaimed, integrations.MessageSending, integrations.MessageReconciling, integrations.CardClaimed, integrations.CardSending}
	// A disabled page can retain a failed cleanup for the administrator. That
	// message's permission failure must not pause unrelated channel traffic.
	return clause.Expr{SQL: `NOT EXISTS (
		SELECT 1 FROM integration_cooldowns cd WHERE cd.integration_id = b.integration_id
			AND cd.destination_id IN ('', ?) AND cd.expires_at > ?
	) AND NOT EXISTS (
		SELECT 1 FROM integration_messages busy JOIN server_integrations bb ON bb.id = busy.binding_id
		WHERE bb.integration_id = b.integration_id AND (
			busy.state = ? OR (busy.destination_id = ? AND (
				(busy.state = ? AND (bb.status_page_id IS NULL OR bb.enabled))
				OR (busy.next_attempt_at > ? AND busy.state IN ?)
			))
		))`, Vars: []any{destination, now.Unix(), integrations.MessageCredentialsBlocked, destination, integrations.MessageDestinationBlocked, now.Unix(), busy}}
}

// Concurrent requests can encounter the same global limit in either order.
// A shorter response must never release the other request's cooldown early.
func recordIntegrationCooldown(tx *gorm.DB, connectionID, destination string, out notification.Outcome) error {
	switch out.State {
	case integrations.MessageGlobalLimited, integrations.MessageGlobalUncertain:
		destination = ""
	case integrations.MessageRateLimited, integrations.MessageLocalUncertain:
	default:
		return nil
	}

	return tx.Exec(`INSERT INTO integration_cooldowns (integration_id, destination_id, expires_at) VALUES (?, ?, ?)
		ON CONFLICT (integration_id, destination_id) DO UPDATE SET expires_at = excluded.expires_at
		WHERE excluded.expires_at > integration_cooldowns.expires_at`, connectionID, destination, out.CooldownUntil.Unix()).Error
}

// ClaimMessage serializes selection across panel processes without holding a
// database transaction open during HTTP. One destination is processed at a time.
func (r *IntegrationRepository) ClaimMessage(ctx context.Context, now time.Time) (*IntegrationClaim, error) {
	var live []string

	ready := make([]notification.DeliveryState, 0, 9)
	uncertain := append(ready, integrations.MessageUncertain, integrations.MessageLocalUncertain, integrations.MessageGlobalUncertain)
	states := append(uncertain, notification.DeliveryPending, integrations.MessageRateLimited, integrations.MessageGlobalLimited)
	ready = append(states, integrations.MessageClaimed, integrations.MessageSending, integrations.MessageReconciling)

	if err := r.db.WithContext(ctx).Table("server_integrations AS b").Joins("JOIN integrations c ON c.id = b.integration_id").
		Where("b.enabled = ? AND c.enabled = ?", true, true).
		Where("EXISTS (SELECT 1 FROM integration_messages ready WHERE ready.binding_id = b.id AND ready.category <> ? AND ready.state IN ? AND ready.next_attempt_at > 0 AND ready.next_attempt_at <= ?)", integrations.CardCategory, ready, now.Unix()).
		Where(integrationDeliveryGate(clause.Column{Table: "b", Name: "destination_id"}, now)).Pluck("b.id", &live).Error; err != nil {
		return nil, err
	}

	if len(live) == 0 {
		return nil, nil
	}

	var claim *IntegrationClaim

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		for _, recovery := range []struct {
			states []notification.DeliveryState
			next   notification.DeliveryState
		}{
			{[]notification.DeliveryState{integrations.MessageClaimed}, notification.DeliveryPending},
			{[]notification.DeliveryState{integrations.MessageSending, integrations.MessageReconciling}, integrations.MessageUncertain},
		} {
			if err := tx.Model(&database.IntegrationMessage{}).Where("category <> ? AND binding_id IN ? AND state IN ? AND next_attempt_at <= ?", integrations.CardCategory, live, recovery.states, now.Unix()).Update("state", recovery.next).Error; err != nil {
				return err
			}
		}

		// A lost lease must not bypass the attempt limit.
		exhausted := tx.Model(&database.IntegrationMessage{}).Where("category <> ? AND binding_id IN ? AND attempts >= ? AND next_attempt_at <= ?", integrations.CardCategory, live, integrations.DeliveryAttempts, now.Unix())
		if err := exhausted.Session(&gorm.Session{}).Where("state IN ?", integrations.UncertainStates()).
			Updates(map[string]any{"state": integrations.MessageUnverified, "next_attempt_at": 0, "error": integrations.UnverifiedMessage}).Error; err != nil {
			return err
		}

		if err := exhausted.Where("state IN ?", []notification.DeliveryState{notification.DeliveryPending, integrations.MessageRateLimited, integrations.MessageGlobalLimited}).
			Updates(map[string]any{"state": notification.DeliveryFailed, "error": integrations.ExhaustedMessage, "next_attempt_at": 0}).Error; err != nil {
			return err
		}

		obsolete := tx.Model(&database.ServerIntegration{}).Select("id").Where("destination_id <> integration_messages.destination_id")
		if err := tx.Model(&database.IntegrationMessage{}).Where("category <> ? AND (state IN ? OR (state = ? AND next_attempt_at <= ?)) AND binding_id IN (?)", integrations.CardCategory, []notification.DeliveryState{notification.DeliveryPending, integrations.MessageRateLimited}, integrations.MessageGlobalLimited, now.Unix(), obsolete).
			Updates(map[string]any{"state": notification.DeliveryFailed, "error": "The channel changed before this notification was sent.", "next_attempt_at": 0}).Error; err != nil {
			return err
		}

		var row database.IntegrationMessage

		query := tx.Table("integration_messages AS m").Select("m.*").
			Joins("JOIN server_integrations b ON b.id = m.binding_id JOIN integrations c ON c.id = b.integration_id").
			Where("m.category <> ?", integrations.CardCategory).
			Where("m.state IN ? AND m.next_attempt_at > 0 AND m.next_attempt_at <= ? AND m.attempts < ? AND b.enabled = ? AND c.enabled = ?", states, now.Unix(), integrations.DeliveryAttempts, true, true).
			Where("m.binding_id IN ?", live).Where(integrationDeliveryGate(clause.Column{Table: "m", Name: "destination_id"}, now)).
			Order(clause.OrderBy{Expression: clause.Expr{SQL: "CASE WHEN m.state IN ? THEN 0 ELSE 1 END, m.next_attempt_at, m.id", Vars: []any{uncertain}}}).Limit(1).Find(&row)
		if query.Error != nil {
			return query.Error
		}

		if row.ID == 0 {
			return nil
		}

		store := NewIntegrationRepository(tx)

		binding, err := store.GetBinding(ctx, row.BindingID)
		if err != nil {
			return err
		}

		connection, err := store.GetConnection(ctx, binding.IntegrationID)
		if err != nil {
			return err
		}

		var server database.Server
		if err := tx.Select("name").Where("id = ?", binding.ServerID).Take(&server).Error; err != nil {
			return err
		}

		reconcile := slices.Contains(uncertain, row.State)

		row.State = integrations.MessageClaimed
		if reconcile {
			row.State = integrations.MessageReconciling
		}

		row.Attempts++

		row.NextAttemptAt = now.Add(integrations.DeliveryLease).Unix()
		if err := tx.Model(&database.IntegrationMessage{}).Where("id = ?", row.ID).Updates(map[string]any{"state": row.State, "attempts": row.Attempts, "next_attempt_at": row.NextAttemptAt}).Error; err != nil {
			return err
		}

		claim = &IntegrationClaim{Message: integrationMessage(row), Connection: connection, ServerID: binding.ServerID, ServerName: server.Name, Reconcile: reconcile}

		return nil
	})

	return claim, err
}

// BeginMessageSend rechecks current settings immediately before the external
// mutation. Only this transition makes an expired lease potentially ambiguous.
func (r *IntegrationRepository) BeginMessageSend(ctx context.Context, claim IntegrationClaim) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		store := NewIntegrationRepository(tx)

		binding, err := store.GetBinding(ctx, claim.BindingID)
		if err != nil {
			return err
		}

		connection, err := store.GetConnection(ctx, binding.IntegrationID)
		if err != nil {
			return err
		}

		if !binding.Enabled || !connection.Enabled {
			return ErrIntegrationDisabled
		}

		if binding.DestinationID != claim.DestinationID {
			return &integrations.DeliveryFailure{Message: "The channel changed before this notification was sent.", Permanent: true}
		}

		if connection.CredentialRef != claim.Connection.CredentialRef || !bytes.Equal(connection.Config, claim.Connection.Config) {
			return ErrIntegrationConflict
		}

		var event serverevents.Event
		if json.Unmarshal(claim.Payload, &event) != nil || event.ServerID != binding.ServerID || !slices.ContainsFunc(binding.Subscriptions, func(subscription serverevents.Subscription) bool { return subscription.Matches(event) }) {
			return &integrations.DeliveryFailure{Message: "The subscription changed before this notification was sent.", Permanent: true}
		}

		return integrationResult(tx.Model(&database.IntegrationMessage{}).Where("id = ? AND state = ? AND attempts = ? AND next_attempt_at = ?", claim.ID, integrations.MessageClaimed, claim.Attempts, claim.NextAttemptAt).Update("state", integrations.MessageSending))
	})
}

// FinishMessage retains a sanitized outcome only for the current lease owner.
func (r *IntegrationRepository) FinishMessage(ctx context.Context, claim IntegrationClaim, externalID string, out notification.Outcome) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		state, message, next := out.State, out.Error, out.Next
		if state == integrations.MessageCredentialsBlocked || state == integrations.MessageDestinationBlocked {
			current, err := NewIntegrationRepository(tx).GetConnection(ctx, claim.Connection.ID)
			if err != nil {
				return err
			}

			if current.CredentialRef != claim.Connection.CredentialRef || !bytes.Equal(current.Config, claim.Connection.Config) {
				state, message, next = notification.DeliveryPending, "Saved integration settings changed; delivery will be checked again.", out.At.Add(5*time.Second)
			}
		}

		if claim.Attempts >= integrations.DeliveryAttempts {
			switch state {
			case notification.DeliveryPending, integrations.MessageRateLimited, integrations.MessageGlobalLimited:
				state, message, next = notification.DeliveryFailed, integrations.ExhaustedMessage, time.Time{}
			case integrations.MessageLocalUncertain, integrations.MessageGlobalUncertain:
				state, message, next = integrations.MessageUnverified, integrations.UnverifiedMessage, time.Time{}
			}
		}

		updates := map[string]any{"state": state, "error": message, "next_attempt_at": next.Unix()}
		if next.IsZero() {
			updates["next_attempt_at"] = 0
		}

		if externalID != "" {
			updates["external_message_id"], updates["delivered_at"] = externalID, out.At.Unix()
		}

		result := tx.Model(&database.IntegrationMessage{}).
			Where("id = ? AND state IN ? AND attempts = ? AND next_attempt_at = ?", claim.ID, []notification.DeliveryState{integrations.MessageClaimed, integrations.MessageSending, integrations.MessageReconciling}, claim.Attempts, claim.NextAttemptAt).Updates(updates)
		if result.Error != nil {
			return result.Error
		}

		if result.RowsAffected != 1 {
			return ErrIntegrationConflict
		}

		return recordIntegrationCooldown(tx, claim.Connection.ID, claim.DestinationID, out)
	})
}

// IntegrationMessageStatus excludes payload data, credentials, and provider IDs.
type IntegrationMessageStatus struct {
	ID            int64                 `json:"id"`
	Category      serverevents.Category `json:"category"`
	Title         string                `json:"title"`
	State         string                `json:"state"`
	Attempts      int                   `json:"attempts"`
	NextAttemptAt int64                 `json:"next_attempt_at"`
	DeliveredAt   int64                 `json:"delivered_at"`
	CreatedAt     int64                 `json:"created_at"`
	Error         string                `json:"error"`
	CanRetry      bool                  `json:"can_retry"`
}

// MessageStatuses returns bounded status pages without revealing event data.
func (r *IntegrationRepository) MessageStatuses(ctx context.Context, bindingID string, categories []serverevents.Category, before int64, state string) ([]IntegrationMessageStatus, error) {
	page, err := r.messageStatusPage(ctx, bindingID, categories, before, state, pagination.Request{Page: 1, Size: 20})
	return page.Items, err
}

// MessageStatusPage applies source permissions and delivery-state filters before paging.
func (r *IntegrationRepository) MessageStatusPage(ctx context.Context, bindingID string, categories []serverevents.Category, state string, request pagination.Request) (pagination.Page[IntegrationMessageStatus], error) {
	return r.messageStatusPage(ctx, bindingID, categories, 0, state, request)
}

func (r *IntegrationRepository) messageStatusPage(ctx context.Context, bindingID string, categories []serverevents.Category, before int64, state string, request pagination.Request) (pagination.Page[IntegrationMessageStatus], error) {
	empty := pagination.New[IntegrationMessageStatus](nil, request, 0)
	if bindingID == "" {
		return empty, nil
	}

	binding, err := r.GetBinding(ctx, bindingID)
	if err != nil {
		return empty, err
	}

	connection, err := r.GetConnection(ctx, binding.IntegrationID)
	if err != nil {
		return empty, err
	}

	query := r.db.WithContext(ctx).Model(&database.IntegrationMessage{}).Where("binding_id = ? AND category IN ? AND state <> ?", bindingID, categories, integrations.MessageReceipt)
	if before > 0 {
		query = query.Where("id < ?", before)
	}

	switch state {
	case "failed":
		query = query.Where("state IN ?", integrations.FailureStates())
	case "delivered":
		query = query.Where("state = ?", state)
	case "uncertain":
		query = query.Where("state IN ?", integrations.UncertainStates())
	case "pending":
		query = query.Where("state IN ?", []notification.DeliveryState{notification.DeliveryPending, integrations.MessageClaimed, integrations.MessageSending, integrations.MessageRateLimited, integrations.MessageGlobalLimited})
	}

	page, err := pagination.Read[database.IntegrationMessage](query.Order("id DESC"), request)
	if err != nil {
		return empty, err
	}

	result := make([]IntegrationMessageStatus, 0, len(page.Items))
	for _, row := range page.Items {
		result = append(result, IntegrationMessageStatusFor(row, binding, connection))
	}

	return pagination.Page[IntegrationMessageStatus]{Items: result, Pagination: page.Pagination}, nil
}

// IntegrationMessageStatusFor shares recovery eligibility between the binding
// history API and the server Activity details, without repeating provider policy.
func IntegrationMessageStatusFor(row database.IntegrationMessage, binding integrations.Binding, connection integrations.Connection) IntegrationMessageStatus {
	var event serverevents.Event

	_ = json.Unmarshal(row.Payload, &event)
	matches := event.Validate() == nil && slices.ContainsFunc(binding.Subscriptions, func(subscription serverevents.Subscription) bool { return subscription.Matches(event) })

	nextAttempt := row.NextAttemptAt
	if row.State == integrations.MessageClaimed || row.State == integrations.MessageSending || row.State == integrations.MessageReconciling {
		nextAttempt = 0
	}

	retry := binding.Enabled && connection.Enabled && matches && retryableMessage(row, binding)

	return IntegrationMessageStatus{ID: row.ID, Category: row.Category, Title: event.Title, State: integrations.DeliveryState(row.State), Attempts: row.Attempts, NextAttemptAt: nextAttempt, DeliveredAt: row.DeliveredAt, CreatedAt: row.CreatedAt, Error: row.Error, CanRetry: retry}
}

func retryableMessage(row database.IntegrationMessage, binding integrations.Binding) bool {
	return row.ExternalMessageID == "" && binding.DestinationID == row.DestinationID &&
		row.State != integrations.MessageUnverified && integrations.FailedMessage(row.State)
}

// RetryMessage fences retries by source, channel and risk of duplicate posting.
func (r *IntegrationRepository) RetryMessage(ctx context.Context, bindingID string, id int64, categories []serverevents.Category, now time.Time) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var row database.IntegrationMessage
		if err := tx.Where("id = ? AND binding_id = ? AND category IN ?", id, bindingID, categories).Take(&row).Error; err != nil {
			return integrationError(err)
		}

		binding, err := NewIntegrationRepository(tx).GetBinding(ctx, bindingID)
		if err != nil {
			return err
		}

		connection, err := NewIntegrationRepository(tx).GetConnection(ctx, binding.IntegrationID)
		if err != nil {
			return err
		}

		if !binding.Enabled || !connection.Enabled {
			return ErrIntegrationDisabled
		}

		if !retryableMessage(row, binding) {
			return ErrIntegrationConflict
		}

		var event serverevents.Event
		if json.Unmarshal(row.Payload, &event) != nil || event.Validate() != nil || !slices.ContainsFunc(binding.Subscriptions, func(subscription serverevents.Subscription) bool { return subscription.Matches(event) }) {
			return ErrIntegrationConflict
		}

		if err := NewIntegrationRepository(tx).ResumeMessages(ctx, binding.IntegrationID, row.DestinationID); err != nil {
			return err
		}

		return tx.Model(&row).Updates(map[string]any{"state": notification.DeliveryPending, "attempts": 0, "next_attempt_at": now.Unix(), "error": ""}).Error
	})
}

// ResumeMessages clears operational pauses after validated settings or an
// explicit retry. It does not requeue other failed notifications.
func (r *IntegrationRepository) ResumeMessages(ctx context.Context, connectionID, destinationID string) error {
	bindings := r.db.Model(&database.ServerIntegration{}).Select("id").Where("integration_id = ?", connectionID)

	query := r.db.WithContext(ctx).Model(&database.IntegrationMessage{}).Where("binding_id IN (?)", bindings)
	if destinationID == "" {
		query = query.Where("state = ?", integrations.MessageCredentialsBlocked)
	} else {
		query = query.Where("(state = ? OR (state = ? AND destination_id = ?))", integrations.MessageCredentialsBlocked, integrations.MessageDestinationBlocked, destinationID)
	}

	return query.Update("state", notification.DeliveryFailed).Error
}
