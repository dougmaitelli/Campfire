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
	"campfire/internal/shared/limits"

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

		if err := enqueuePush(tx, item.ID, time.Now()); err != nil {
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

// PruneAlertTargets removes state for targets that were deleted or disabled.
func (r *NotificationRepository) PruneAlertTargets(ctx context.Context) error {
	if err := r.db.WithContext(ctx).Where("target_type = ? AND target_id NOT IN (SELECT id FROM sparks WHERE disabled = false)", notification.TargetSpark).Delete(&database.AlertState{}).Error; err != nil {
		return err
	}

	return r.db.WithContext(ctx).Where("target_type = ? AND target_id NOT IN (SELECT servers.id FROM servers JOIN sparks ON sparks.id = servers.spark_id WHERE sparks.disabled = false)", notification.TargetServer).Delete(&database.AlertState{}).Error
}

// DueDeliveries loads a bounded batch; only the single panel delivery worker sends it.
func (r *NotificationRepository) DueDeliveries(ctx context.Context, now time.Time) ([]database.NotificationDelivery, error) {
	items := make([]database.NotificationDelivery, 0)
	err := r.db.WithContext(ctx).Preload("Notification").Where("state = ? AND next_attempt_at <= ?", notification.DeliveryPending, now.Unix()).Order("next_attempt_at, notification_id").Limit(10).Find(&items).Error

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

// FinishDelivery records a bounded retry policy separately from the inbox.
func (r *NotificationRepository) FinishDelivery(ctx context.Context, item database.NotificationDelivery, message string, now time.Time) error {
	item.Attempts++

	item.Error = message
	if message == "" {
		item.State = notification.DeliveryDelivered
		item.DeliveredAt = now.Unix()
	} else if item.Attempts >= limits.DeliveryAttempts {
		item.State = notification.DeliveryFailed
	} else {
		item.NextAttemptAt = now.Add(limits.DeliveryRetryBase * time.Duration(1<<(item.Attempts-1))).Unix()
	}

	return r.db.WithContext(ctx).Model(&database.NotificationDelivery{}).Where("notification_id = ? AND state = ?", item.NotificationID, notification.DeliveryPending).Select("State", "Attempts", "NextAttemptAt", "DeliveredAt", "Error").Updates(item).Error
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
	return requeueFailedDeliveries(r.db.WithContext(ctx), now).Error
}

// RetryServerDelivery requeues one exhausted delivery belonging to the specified server.
func (r *NotificationRepository) RetryServerDelivery(ctx context.Context, serverID string, notificationID int64, now time.Time) error {
	serverNotifications := r.db.Model(&database.Notification{}).Select("id").Where("target_type = ? AND target_id = ?", notification.TargetServer, serverID)
	query := r.db.WithContext(ctx).Where("notification_id = ? AND notification_id IN (?)", notificationID, serverNotifications)

	result := requeueFailedDeliveries(query, now)
	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected != 1 {
		return ErrAccessConflict
	}

	return nil
}

func requeueFailedDeliveries(query *gorm.DB, now time.Time) *gorm.DB {
	return query.Model(&database.NotificationDelivery{}).Where("state = ?", notification.DeliveryFailed).Updates(map[string]any{
		"state": notification.DeliveryPending, "attempts": 0, "next_attempt_at": now.Unix(), "delivered_at": 0, "error": "",
	})
}
