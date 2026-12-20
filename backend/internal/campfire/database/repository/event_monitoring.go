package repository

import (
	"fmt"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/notification"

	"gorm.io/gorm"
)

func monitoringAlertRecord(event events.MonitoringAlertChanged, at time.Time) database.MonitoringAlert {
	row := database.MonitoringAlert{ID: event.ID, TargetType: event.TargetType, TargetID: event.TargetID, Code: event.Code, Kind: notification.KindAlert, Severity: notification.SeverityWarning, Title: fmt.Sprintf("%s — %s alert", event.Name, event.Code), Body: event.Body, CreatedAt: at.Unix()}
	if event.Code == "health" || event.Code == "quota" {
		row.Severity = notification.SeverityFailure
	}

	if !event.Active {
		row.Kind, row.Severity = notification.KindRecovery, notification.SeveritySuccess
		row.Title = fmt.Sprintf("%s — %s recovered", event.Name, event.Code)
		row.Body = "The " + event.Code + " condition has remained healthy for the configured recovery period."
	}

	return row
}

func (*EventPublisher) monitoringAlert(tx *gorm.DB, pub *publication) (bool, error) {
	changed, ok := pub.source.(events.MonitoringAlertChanged)
	if !ok {
		return false, nil
	}

	if changed.ID == "" || changed.TargetID == "" || changed.Code == "" || (changed.TargetType != notification.TargetServer && changed.TargetType != notification.TargetSpark) {
		return true, ErrAccessInput
	}

	row := monitoringAlertRecord(changed, pub.at)

	return true, tx.Create(&row).Error
}
