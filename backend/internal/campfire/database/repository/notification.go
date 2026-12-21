package repository

import (
	"context"
	"errors"
	"strconv"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"

	"gorm.io/gorm"
)

// ErrNotificationNotFound hides other users' messages and inaccessible targets.
var ErrNotificationNotFound = errors.New("notification not found")

// NotificationRepository persists inboxes, alert transitions and external delivery.
type NotificationRepository struct{ db *gorm.DB }

// NewNotificationRepository uses the panel's database and access assignments.
func NewNotificationRepository(db *gorm.DB) *NotificationRepository {
	return &NotificationRepository{db: db}
}

// NotificationAccess carries effective request permissions, including token scopes.
type NotificationAccess struct {
	UserID                       int64
	Admin, ServerView, SparkView bool
}

// NotificationView includes the requesting user's own read timestamp.
type NotificationView struct {
	database.Notification
	ReadAt int64 `json:"read_at"`
}

func notificationVisible(tx *gorm.DB, access NotificationAccess) *gorm.DB {
	return tx.Model(&database.Notification{}).Joins("JOIN notification_recipients ON notification_recipients.notification_id = notifications.id AND notification_recipients.user_id = ?", access.UserID).
		Where("(notifications.target_type = ? AND notifications.target_id = ?) OR (notifications.target_type = ? AND ? AND (? OR notifications.target_id IN (?))) OR (notifications.target_type = ? AND ?)", notification.TargetAccount, strconv.FormatInt(access.UserID, 10), notification.TargetServer, access.ServerView, access.Admin, visibleServers(tx, access.UserID), notification.TargetSpark, access.SparkView)
}

// List applies live access before pagination and never returns another inbox.
func (r *NotificationRepository) List(ctx context.Context, access NotificationAccess, before int64, unread bool) ([]NotificationView, error) {
	items := make([]NotificationView, 0)

	query := notificationVisible(r.db.WithContext(ctx), access)
	if before > 0 {
		query = query.Where("notifications.id < ?", before)
	}

	if unread {
		query = query.Where("notification_recipients.read_at = 0")
	}

	err := query.Select("notifications.*, notification_recipients.read_at AS read_at").Order("notifications.id DESC").Limit(100).Scan(&items).Error

	return items, err
}

// Page applies inbox access and the unread filter before counting and paging.
func (r *NotificationRepository) Page(ctx context.Context, access NotificationAccess, unread bool, request pagination.Request) (pagination.Page[NotificationView], error) {
	query := notificationVisible(r.db.WithContext(ctx), access)
	if unread {
		query = query.Where("notification_recipients.read_at = 0")
	}

	return pagination.Read[NotificationView](query.Select("notifications.*, notification_recipients.read_at AS read_at").Order("notifications.id DESC"), request)
}

// Unread counts only messages still visible with the user's current permissions.
func (r *NotificationRepository) Unread(ctx context.Context, access NotificationAccess) (int64, error) {
	var count int64

	err := notificationVisible(r.db.WithContext(ctx), access).Where("notification_recipients.read_at = 0").Count(&count).Error

	return count, err
}

// MarkRead changes only the caller's receipt; revoked targets remain inaccessible.
func (r *NotificationRepository) MarkRead(ctx context.Context, access NotificationAccess, id int64, read bool, now time.Time) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var count int64
		if err := notificationVisible(tx, access).Where("notifications.id = ?", id).Count(&count).Error; err != nil {
			return err
		}

		if count == 0 {
			return ErrNotificationNotFound
		}

		stamp := int64(0)
		if read {
			stamp = now.Unix()
		}

		return tx.Model(&database.NotificationRecipient{}).Where("notification_id = ? AND user_id = ?", id, access.UserID).Update("read_at", stamp).Error
	})
}

// MarkAllRead uses an upper bound so newly arriving messages are not acknowledged.
func (r *NotificationRepository) MarkAllRead(ctx context.Context, access NotificationAccess, through int64, now time.Time) error {
	query := notificationVisible(r.db.WithContext(ctx), access)
	if through > 0 {
		query = query.Where("notifications.id <= ?", through)
	}

	return r.db.WithContext(ctx).Model(&database.NotificationRecipient{}).Where("user_id = ? AND read_at = 0 AND notification_id IN (?)", access.UserID, query.Select("notifications.id")).Update("read_at", now.Unix()).Error
}

func storeNotification(tx *gorm.DB, item *database.Notification, queue bool) error {
	if err := tx.Create(item).Error; err != nil {
		return err
	}

	users := tx.Model(&database.User{}).Where("disabled = false")

	switch item.TargetType {
	case notification.TargetAccount:
		users = users.Where("id = ?", item.TargetID)
	case notification.TargetSpark:
		users = users.Where("role_id = ?", database.AdminRole)
	case notification.TargetServer:
		users = users.Where("users.role_id = ? OR users.id IN (SELECT owner_user_id FROM servers WHERE id = ?) OR EXISTS (SELECT 1 FROM server_access_grants JOIN role_permissions ON role_permissions.role_id = server_access_grants.access_role_id WHERE server_id = ? AND permission = ? AND (server_access_grants.user_id = users.id OR server_access_grants.role_id = users.role_id))", database.AdminRole, item.TargetID, item.TargetID, accessperm.ServerView)
	default:
		return ErrAccessInput
	}

	var ids []int64
	if err := users.Pluck("id", &ids).Error; err != nil {
		return err
	}

	recipients := make([]database.NotificationRecipient, 0, len(ids))
	for _, id := range ids {
		recipients = append(recipients, database.NotificationRecipient{NotificationID: item.ID, UserID: id})
	}

	if len(recipients) > 0 {
		if err := tx.Omit("Notification", "User").CreateInBatches(recipients, 100).Error; err != nil {
			return err
		}

		if err := enqueuePush(tx, item.ID, item.CreatedAt); err != nil {
			return err
		}
	}

	if queue {
		return tx.Omit("Notification").Create(&database.NotificationDelivery{NotificationID: item.ID, State: notification.DeliveryPending, NextAttemptAt: item.CreatedAt}).Error
	}

	return nil
}

// Emit atomically stores a message, recipients and optional external delivery.
func (r *NotificationRepository) Emit(ctx context.Context, item *database.Notification, queue bool) error {
	publication, err := NewEventPublisher(r.db, queue).Publish(ctx, events.NotificationRequested{Message: item.Message, ID: item.ID, SourceKey: item.SourceKey, TargetType: item.TargetType, TargetID: item.TargetID, Kind: item.Kind, Severity: item.Severity, Title: item.Title, Body: item.Body}, time.Unix(item.CreatedAt, 0))
	if err == nil {
		item.ID = publication.NotificationID
	}

	return err
}

// Observe commits a monitoring transition and every publication handler together.
func (r *NotificationRepository) Observe(ctx context.Context, key string, queue bool, transition func(*database.AlertState) *events.MonitoringAlertChanged) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var state database.AlertState
		if err := tx.Take(&state, "key = ?", key).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		state.Key = key

		item := transition(&state)
		if err := tx.Save(&state).Error; err != nil {
			return err
		}

		if item != nil {
			_, err := NewEventPublisher(tx, queue).Publish(ctx, *item, time.Unix(state.LastObservedAt, 0))
			return err
		}

		return nil
	})
}

// ClearAlert forgets a deliberately disabled condition without claiming recovery.
func (r *NotificationRepository) ClearAlert(ctx context.Context, key string) error {
	return r.db.WithContext(ctx).Delete(&database.AlertState{}, "key = ?", key).Error
}

// Recipients, terminal deliveries and expired push jobs cascade with the message.
// Keep active deliveries and the inbox rows used for plugin throttling.
func pruneNotifications(tx *gorm.DB, before, now time.Time, batch int) *gorm.DB {
	if latest := now.Add(-pluginDuplicateWindow); before.After(latest) {
		before = latest
	}

	expired := tx.Model(&database.Notification{}).Select("id").Where("created_at < ?", before.Unix()).
		Where("NOT EXISTS (SELECT 1 FROM notification_deliveries WHERE notification_id = notifications.id AND state = ?)", notification.DeliveryPending).
		Where(`NOT EXISTS (SELECT 1 FROM push_jobs WHERE notification_id = notifications.id
			AND (expires_at > ? OR (lease <> '' AND next_attempt_at > ?)))`, now.Unix(), now.Unix()).
		Order("created_at").Limit(batch)

	return tx.Where("id IN (?)", expired).Delete(&database.Notification{})
}

// PruneAlertTargets removes state for targets that were deleted or disabled.
func (r *NotificationRepository) PruneAlertTargets(ctx context.Context) error {
	if err := r.db.WithContext(ctx).Where("target_type = ? AND target_id NOT IN (SELECT id FROM sparks WHERE disabled = false)", notification.TargetSpark).Delete(&database.AlertState{}).Error; err != nil {
		return err
	}

	return r.db.WithContext(ctx).Where("target_type = ? AND target_id NOT IN (SELECT servers.id FROM servers JOIN sparks ON sparks.id = servers.spark_id WHERE sparks.disabled = false)", notification.TargetServer).Delete(&database.AlertState{}).Error
}

// ExpireDeliveries retires stale work even while providers are disabled. Inspect
// creation time as well as stored deadlines for jobs queued under older limits.
func (r *NotificationRepository) ExpireDeliveries(ctx context.Context, now time.Time) (bool, error) {
	const batch = 500

	db := r.db.WithContext(ctx)
	cutoff := now.Add(-notification.DeliveryTTL).Unix()

	// Apprise has a single batch worker and no per-item lease. Stop sends at
	// the deadline, but let a response already received finish committing.
	settled := now.Add(-notification.DeliveryTTL - notification.SettlementTimeout).Unix()

	var ids []int64
	if err := db.Model(&database.NotificationDelivery{}).
		Joins("JOIN notifications n ON n.id = notification_deliveries.notification_id").
		Where("state = ? AND (n.created_at <= ? OR attempts >= ?)", notification.DeliveryPending, settled, notification.DeliveryAttempts).
		Limit(batch).Pluck("notification_id", &ids).Error; err != nil {
		return false, err
	}

	if len(ids) > 0 {
		if err := db.Model(&database.NotificationDelivery{}).
			Where("notification_id IN ? AND state = ?", ids, notification.DeliveryPending).
			Updates(map[string]any{"state": notification.DeliveryFailed, "next_attempt_at": 0, "error": notification.ExpiredMessage}).Error; err != nil {
			return false, err
		}
	}

	more := len(ids) == batch
	ids = ids[:0]

	if err := db.Model(&database.PushJob{}).
		Joins("JOIN notifications n ON n.id = push_jobs.notification_id").
		Where("lease = '' OR next_attempt_at <= ?", now.Unix()).
		Where("expires_at <= ? OR n.created_at <= ? OR attempts >= ?", now.Unix(), cutoff, notification.DeliveryAttempts).
		Limit(batch).Pluck("push_jobs.id", &ids).Error; err != nil {
		return false, err
	}

	if len(ids) > 0 {
		if err := db.Where("lease = '' OR next_attempt_at <= ?", now.Unix()).Delete(&database.PushJob{}, ids).Error; err != nil {
			return false, err
		}
	}

	return more || len(ids) == batch, nil
}

// DueDeliveries loads a bounded batch; only the single panel delivery worker sends it.
func (r *NotificationRepository) DueDeliveries(ctx context.Context, now time.Time) ([]database.NotificationDelivery, error) {
	items := make([]database.NotificationDelivery, 0)
	err := r.db.WithContext(ctx).Joins("Notification").
		Where("state = ? AND next_attempt_at <= ? AND attempts < ?", notification.DeliveryPending, now.Unix(), notification.DeliveryAttempts).
		Where(`"Notification".created_at > ?`, now.Add(-notification.DeliveryTTL).Unix()).
		Order("next_attempt_at, notification_id").Limit(10).Find(&items).Error

	return items, err
}

// PrepareDelivery localizes personal messages and discards queued deliveries whose
// recipient no longer exists. Shared destinations receive the original English text.
func (r *NotificationRepository) PrepareDelivery(ctx context.Context, n *database.Notification) (bool, error) {
	if n.TargetType != notification.TargetAccount {
		return true, nil
	}

	var user database.User
	if err := r.db.WithContext(ctx).Select("language").Where("id = ?", n.TargetID).Take(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, r.db.WithContext(ctx).Where("notification_id = ? AND state = ?", n.ID, notification.DeliveryPending).Delete(&database.NotificationDelivery{}).Error
		}

		return false, err
	}

	n.Title, n.Body = n.Message.Render(user.Language, n.Title, n.Body)

	return true, nil
}

// FinishDelivery records the current attempt without changing inbox read state.
func (r *NotificationRepository) FinishDelivery(ctx context.Context, item database.NotificationDelivery, out notification.Outcome) error {
	item.State, item.Error, item.NextAttemptAt = out.State, out.Error, 0

	switch out.State {
	case notification.DeliveryDelivered:
		item.DeliveredAt = out.At.Unix()
	case notification.DeliveryPending:
		item.NextAttemptAt = out.Next.Unix()
	}

	query := r.db.WithContext(ctx).Model(&database.NotificationDelivery{}).
		Where("notification_id = ? AND state = ? AND attempts = ?", item.NotificationID, notification.DeliveryPending, item.Attempts)
	if !out.Skipped {
		item.Attempts++
	}

	return query.Select("State", "Attempts", "NextAttemptAt", "Error", "DeliveredAt").Updates(item).Error
}

// DeliveryCounts exposes only aggregate status, never endpoint credentials.
func (r *NotificationRepository) DeliveryCounts(ctx context.Context) (int64, int64, error) {
	var pending, failed int64
	if err := r.db.WithContext(ctx).Model(&database.NotificationDelivery{}).Where("state = ?", notification.DeliveryPending).Count(&pending).Error; err != nil {
		return 0, 0, err
	}

	err := r.db.WithContext(ctx).Model(&database.NotificationDelivery{}).Where("state = ?", notification.DeliveryFailed).Count(&failed).Error

	return pending, failed, err
}

// RetryDeliveries explicitly requeues exhausted external deliveries.
func (r *NotificationRepository) RetryDeliveries(ctx context.Context, now time.Time) error {
	return r.requeueFailedDeliveries(ctx, r.db.Model(&database.Notification{}), now).Error
}

// RetryServerDelivery requeues one exhausted delivery belonging to the specified server.
func (r *NotificationRepository) RetryServerDelivery(ctx context.Context, serverID string, notificationID int64, now time.Time) error {
	item := r.db.Model(&database.Notification{}).Where("id = ? AND target_type = ? AND target_id = ?", notificationID, notification.TargetServer, serverID)

	result := r.requeueFailedDeliveries(ctx, item, now)
	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected != 1 {
		return ErrAccessConflict
	}

	return nil
}

func (r *NotificationRepository) requeueFailedDeliveries(ctx context.Context, items *gorm.DB, now time.Time) *gorm.DB {
	live := items.Select("id").Where("created_at > ?", now.Add(-notification.DeliveryTTL).Unix())

	return r.db.WithContext(ctx).Model(&database.NotificationDelivery{}).Where("state = ? AND notification_id IN (?)", notification.DeliveryFailed, live).Updates(map[string]any{
		"state": notification.DeliveryPending, "attempts": 0, "next_attempt_at": now.Unix(), "delivered_at": 0, "error": "",
	})
}
