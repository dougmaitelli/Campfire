package repository

import (
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
)

const (
	pluginNoticesPerMinute = 5
	pluginDuplicateWindow  = 5 * time.Minute
)

func publishPluginNotice(tx *gorm.DB, w plugins.Work, notice plugins.Notice, now int64) (plugins.NoticeOutcome, error) {
	if !notice.Valid() {
		return "", plugins.ErrInvalid
	}

	if err := checkPluginCapability(tx, w, plugins.PermissionNotificationsSend); err != nil {
		return "", err
	}

	result, err := NewEventPublisher(tx, false).Publish(tx.Statement.Context, events.PluginNotificationRequested{
		PluginID: w.PluginID, ServerID: w.ServerID, Title: notice.Title, Body: notice.Body,
	}, time.Unix(now, 0))

	return result.NoticeOutcome, err
}

// Use committed inbox rows as the quota ledger. Publication is serialized with
// other writes, including across processes. Suppression never replays the guest.
func notifyFromPlugin(tx *gorm.DB, event events.PluginNotificationRequested, at time.Time) (EventPublication, error) {
	var usage struct{ Recent, Duplicates int64 }
	if err := tx.Model(&database.Notification{}).
		Select(`COUNT(CASE WHEN created_at > ? THEN 1 END) AS recent,
			COUNT(CASE WHEN target_id = ? AND plugin_title = ? AND body = ? THEN 1 END) AS duplicates`,
			at.Add(-time.Minute).Unix(), event.ServerID, event.Title, event.Body).
		Where("kind = 'plugin' AND plugin_id = ? AND created_at > ?", event.PluginID, at.Add(-pluginDuplicateWindow).Unix()).
		Scan(&usage).Error; err != nil {
		return EventPublication{}, err
	}

	if usage.Duplicates != 0 {
		return EventPublication{NoticeOutcome: plugins.NoticeDuplicate}, nil
	}

	if usage.Recent >= pluginNoticesPerMinute {
		return EventPublication{NoticeOutcome: plugins.NoticeRateLimited}, nil
	}

	var server database.Server
	if err := tx.Select("name").Where("id = ?", event.ServerID).Take(&server).Error; err != nil {
		return EventPublication{}, err
	}

	item := database.Notification{
		PluginID: event.PluginID, TargetType: notification.TargetServer, TargetID: event.ServerID,
		Kind: notification.KindPlugin, Severity: notification.SeverityInfo,
		PluginTitle: event.Title, Body: event.Body, CreatedAt: at.Unix(),
		Title: "[Plugin: " + event.PluginID + "] " + server.Name + ": " + event.Title,
	}
	if err := storeNotification(tx, &item, false); err != nil {
		return EventPublication{}, err
	}

	return EventPublication{NotificationID: item.ID, NoticeOutcome: plugins.NoticeCreated}, nil
}
