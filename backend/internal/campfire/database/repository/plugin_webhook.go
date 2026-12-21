package repository

import (
	"context"
	"crypto/rand"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	pluginWebhooksPerMinute = 30
	pluginWebhookRateWindow = time.Minute
)

// WebhookKey loads only an enabled grant's credential reference and revision.
// No write lock is held while reading the key or authenticating the sender.
func (r *PluginRepository) WebhookKey(ctx context.Context, id, server string) (generation, ref string, err error) {
	var row database.Plugin
	if err := actionGrant(r.db.WithContext(ctx), id, server).Select("plugins.generation, plugins.secret_refs").Find(&row).Error; err != nil {
		return "", "", err
	}

	ref = row.SecretRefs[plugins.WebhookSecretKey]
	if ref == "" {
		return "", "", plugins.ErrConflict
	}

	return row.Generation, ref, nil
}

// EnqueueWebhook binds authentication to an unchanged installation and grant.
func (r *PluginRepository) EnqueueWebhook(ctx context.Context, req *plugins.WebhookRequest, generation string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		target, err := readActionTarget(actionGrant(tx, req.PluginID, req.ServerID))
		if err != nil {
			return err
		}

		now := time.Now().Unix()
		if !req.Fresh(now) {
			return plugins.ErrConflict
		}

		// Authentication succeeded against a snapshot that changed before
		// enqueue. Ask the sender to retry rather than rejecting its credentials.
		if target.Generation != generation {
			return plugins.ErrUnavailable
		}

		trigger := plugins.ActionTrigger{
			Mode: plugins.ActionWebhook, ActionID: req.ActionID, Server: req.ServerID, RunID: rand.Text(), Webhook: &req.Webhook,
		}

		return enqueueAction(tx, &target, &trigger, 0, now)
	})
}

// A duplicate succeeds without consuming a slot, even when the queue or rate
// budget is full. A rejected new run rolls its receipt back with the enqueue.
func recordWebhook(tx *gorm.DB, id, delivery string, now int64) (bool, error) {
	// A timestamp five minutes ahead is still valid ten minutes from now.
	cutoff := now - 2*plugins.WebhookSkew
	receipt := database.PluginWebhookReceipt{PluginID: id, DeliveryID: delivery, AcceptedAt: now}

	result := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "plugin_id"}, {Name: "delivery_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"accepted_at"}),
		Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("plugin_webhook_receipts.accepted_at < ?", cutoff)}},
	}).Create(&receipt)
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}

	since := now - int64(pluginWebhookRateWindow/time.Second)

	var recent int64
	if err := tx.Model(&database.PluginWebhookReceipt{}).Where("plugin_id = ? AND accepted_at > ?", id, since).Count(&recent).Error; err != nil {
		return false, err
	}

	if recent > pluginWebhooksPerMinute {
		return false, plugins.ErrQueueFull
	}

	// Sweep across all installations, including those that no longer exist.
	old := tx.Model(&database.PluginWebhookReceipt{}).Select("plugin_id, delivery_id").
		Where("accepted_at < ?", cutoff).Order("accepted_at").Limit(pluginTrimBatch)
	err := tx.Where("(plugin_id, delivery_id) IN (?)", old).Delete(&database.PluginWebhookReceipt{}).Error

	return true, err
}
