package database

import (
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/notification"
)

// Notification is an immutable message; read state belongs to each recipient.
type Notification struct {
	Message    *locale.Notification  `gorm:"type:text;serializer:json" json:"-"`
	ID         int64                 `gorm:"primaryKey;autoIncrement" json:"id"`
	SourceKey  string                `gorm:"type:text;not null;default:'';index" json:"source_key,omitempty"`
	TargetType notification.Target   `gorm:"type:text;not null;index:idx_notifications_target,priority:1" json:"target_type"`
	TargetID   string                `gorm:"type:text;not null;index:idx_notifications_target,priority:2" json:"target_id"`
	Kind       notification.Kind     `gorm:"type:text;not null" json:"kind"`
	Severity   notification.Severity `gorm:"type:text;not null" json:"severity"`
	Title      string                `gorm:"type:text;not null" json:"title"`
	Body       string                `gorm:"type:text;not null" json:"body"`
	CreatedAt  int64                 `gorm:"not null;autoCreateTime:false;index:idx_notifications_expiry;index:idx_notifications_plugin_time,priority:2" json:"created_at"`

	// Match the guest title independently of the server name in Title.
	PluginID    string `gorm:"type:text;not null;default:'';index:idx_notifications_plugin_time,priority:1,where:kind = 'plugin'" json:"plugin_id,omitempty"`
	PluginTitle string `gorm:"type:text;not null;default:''" json:"-"`
}

// NotificationRecipient snapshots recipients without retaining revoked access.
type NotificationRecipient struct {
	NotificationID int64        `gorm:"primaryKey;autoIncrement:false"`
	Notification   Notification `gorm:"foreignKey:NotificationID;constraint:OnDelete:CASCADE"`
	UserID         int64        `gorm:"primaryKey;autoIncrement:false;index:idx_notification_recipients_user_unread,priority:1"`
	User           User         `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
	ReadAt         int64        `gorm:"not null;default:0;index:idx_notification_recipients_user_unread,priority:2"`
}

// NotificationDelivery queues optional external delivery independently of read state.
type NotificationDelivery struct {
	NotificationID int64                      `gorm:"primaryKey;autoIncrement:false"`
	Notification   Notification               `gorm:"foreignKey:NotificationID;constraint:OnDelete:CASCADE"`
	State          notification.DeliveryState `gorm:"type:text;not null;index:idx_notification_deliveries_due,priority:1"`
	Attempts       int                        `gorm:"not null"`
	NextAttemptAt  int64                      `gorm:"not null;index:idx_notification_deliveries_due,priority:2"`
	DeliveredAt    int64                      `gorm:"not null"`
	Error          string                     `gorm:"type:text;not null"`
}

// AlertState persists transitions so a restart does not repeat active alerts.
type AlertState struct {
	Key            string              `gorm:"type:text;primaryKey"`
	TargetType     notification.Target `gorm:"type:text;not null;index"`
	TargetID       string              `gorm:"type:text;not null;index"`
	Active         bool                `gorm:"not null"`
	Since          int64               `gorm:"not null"`
	RecoverySince  int64               `gorm:"not null"`
	LastObservedAt int64               `gorm:"not null"`
}
