package repository

import (
	"context"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
	"campfire/internal/shared/limits"

	"gorm.io/gorm"
)

const (
	messageRetireBatch  = 100
	messageHistoryLimit = 10000
	messageReceiptAge   = 90 * limits.Day
	messageReceiptLimit = 100000
)

// Retire stale notifications independently of connection settings, pauses and
// provider cooldowns. A worker on its last attempt still owns its active lease.
func (r *IntegrationRepository) retireMessageBatch(ctx context.Context, now time.Time) (int, error) {
	cutoff := now.Add(-notification.DeliveryTTL).Unix()
	ttl := int64(notification.DeliveryTTL / time.Second)
	stopped := r.db.WithContext(ctx).Model(&database.IntegrationMessage{}).
		Where("category <> ?", integrations.CardCategory).
		Where("state NOT IN ? OR next_attempt_at <= ?", messageLeases, now.Unix()).
		Where(`((state IN ? AND created_at <= ?) OR
			(state IN ? AND (attempts >= ? OR next_attempt_at >= created_at + ?)))`,
			messageActive, cutoff, messageWork, notification.DeliveryAttempts, ttl)

	var ids []int64
	if err := stopped.Session(&gorm.Session{}).Limit(messageRetireBatch).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return 0, err
	}

	// Recheck eligibility at the write, in case another worker settled a lease.
	err := stopped.Where("id IN ?", ids).Updates(map[string]any{
		"state": gorm.Expr("CASE WHEN state IN ? THEN ? ELSE ? END", messageChecks, integrations.MessageUnverified, notification.DeliveryFailed),
		"error": gorm.Expr("CASE WHEN state IN ? THEN ? WHEN created_at <= ? OR next_attempt_at >= created_at + ? THEN ? ELSE ? END",
			messageChecks, integrations.UnverifiedMessage, cutoff, ttl, notification.ExpiredMessage, integrations.ExhaustedMessage),
		"next_attempt_at": 0,
	}).Error

	return len(ids), err
}

// PruneMessageHistory drains expired work before compacting terminal history
// into deduplication receipts. Zero history age disables only age-based compaction.
func (r *IntegrationRepository) PruneMessageHistory(ctx context.Context, now time.Time, historyAge time.Duration) error {
	for {
		count, err := r.retireMessageBatch(ctx, now)
		if err != nil {
			return err
		}

		if count < messageRetireBatch {
			break
		}
	}

	var bindings []string

	states := []notification.DeliveryState{notification.DeliveryDelivered, notification.DeliveryFailed, integrations.MessageUnverified, integrations.MessageReceipt}
	if err := r.db.WithContext(ctx).Model(&database.IntegrationMessage{}).
		Where("category <> ? AND state IN ?", integrations.CardCategory, states).
		Distinct().Pluck("binding_id", &bindings).Error; err != nil {
		return err
	}

	for _, binding := range bindings {
		if err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
			for _, policy := range []struct {
				states []notification.DeliveryState
				age    time.Duration
				limit  int
				purge  bool
			}{
				{states[:3], historyAge, messageHistoryLimit, false},
				{states[3:], messageReceiptAge, messageReceiptLimit, true},
			} {
				query := tx.Model(&database.IntegrationMessage{}).
					Where("binding_id = ? AND category <> ? AND state IN ?", binding, integrations.CardCategory, policy.states)

				var cutoff database.IntegrationMessage
				if err := query.Session(&gorm.Session{}).Select("id", "created_at").
					Order("created_at DESC, id DESC").Offset(policy.limit).Limit(1).Find(&cutoff).Error; err != nil {
					return err
				}

				// Use the stricter boundary. The count cutoff includes its row;
				// the age cutoff keeps messages exactly on the boundary.
				before := now.Add(-policy.age).Unix()
				switch {
				case policy.age > 0 && (cutoff.ID == 0 || cutoff.CreatedAt < before):
					query = query.Where("created_at < ?", before)
				case cutoff.ID != 0:
					query = query.Where("created_at < ? OR (created_at = ? AND id <= ?)", cutoff.CreatedAt, cutoff.CreatedAt, cutoff.ID)
				default:
					continue
				}

				if policy.purge {
					if err := query.Delete(&database.IntegrationMessage{}).Error; err != nil {
						return err
					}
				} else if err := query.Updates(map[string]any{
					"state": integrations.MessageReceipt, "payload": "{}", "error": "",
					"external_message_id": "", "delivered_at": 0, "attempts": 0, "next_attempt_at": 0,
				}).Error; err != nil {
					return err
				}
			}

			return nil
		}); err != nil {
			return err
		}
	}

	return r.db.WithContext(ctx).Where("expires_at <= ?", now.Unix()).Delete(&database.IntegrationCooldown{}).Error
}
