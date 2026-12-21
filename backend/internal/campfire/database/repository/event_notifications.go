package repository

import (
	"strconv"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/notification"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

// panelNotification owns which application events create an inbox notification.
// Console alerts retain safe, author-written guidance.
func (p *EventPublisher) panelNotification(tx *gorm.DB, pub *publication) (bool, error) {
	var item database.Notification

	switch event := pub.source.(type) {
	case events.MonitoringAlertChanged:
		alert := monitoringAlertRecord(event, pub.at)
		item = database.Notification{Message: event.Message, SourceKey: "monitoring_alert:" + alert.ID, TargetType: alert.TargetType, TargetID: alert.TargetID, Kind: alert.Kind, Severity: alert.Severity, Title: alert.Title, Body: alert.Body, CreatedAt: alert.CreatedAt}
	case events.ConsoleAlertDetected:
		severity := notification.SeverityWarning
		if event.Alert.Severity == model.LogError {
			severity = notification.SeverityFailure
		}

		item = database.Notification{SourceKey: "console_alert:" + event.Alert.ID, TargetType: notification.TargetServer, TargetID: event.ServerID, Kind: notification.KindAlert, Severity: severity, Title: event.ServerName + ": " + event.Alert.Title, Body: event.Alert.Message, CreatedAt: pub.at.Unix()}
	case events.PluginSuspended:
		return true, notifyPluginSuspension(tx, event.PluginID, pub.at)
	case events.PluginNotificationRequested:
		result, err := notifyFromPlugin(tx, event, pub.at)
		pub.result = result

		return true, err
	case events.NotificationRequested:
		item = database.Notification{Message: event.Message, ID: event.ID, SourceKey: event.SourceKey, TargetType: event.TargetType, TargetID: event.TargetID, Kind: event.Kind, Severity: event.Severity, Title: event.Title, Body: event.Body, CreatedAt: pub.at.Unix()}
	default:
		return false, nil
	}

	if !events.ValidSourceKey(item.SourceKey) {
		return true, ErrAccessInput
	}

	if err := storeNotification(tx, &item, p.queueExternal); err != nil {
		return true, err
	}

	pub.result.NotificationID = item.ID

	return true, nil
}

// Suspension is an account notice, not a server event. Never forward it to
// Apprise, even when external delivery is enabled for this publisher.
func notifyPluginSuspension(tx *gorm.DB, id string, at time.Time) error {
	var admins []int64
	if err := tx.Model(&database.User{}).Where("role_id = ? AND disabled = false", database.AdminRole).Pluck("id", &admins).Error; err != nil {
		return err
	}

	en := locale.For(locale.English)
	for _, admin := range admins {
		item := database.Notification{
			TargetType: notification.TargetAccount, TargetID: strconv.FormatInt(admin, 10),
			Kind: notification.KindAlert, Severity: notification.SeverityFailure,
			Message: &locale.Notification{Key: "plugin.fault", Name: id}, CreatedAt: at.Unix(),
			Title: en.Text("notification.plugin.fault.title", id),
			Body:  en.Text("notification.plugin.fault.body"),
		}
		if err := storeNotification(tx, &item, false); err != nil {
			return err
		}
	}

	return nil
}
