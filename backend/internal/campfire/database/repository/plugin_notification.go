package repository

import (
	"strconv"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/notification"

	"gorm.io/gorm"
)

// Keep this in the suspension transaction. A failed plugin must not deliver
// its own failure notice or disclose operational details outside the panel.
func notifyPluginFault(tx *gorm.DB, id string) error {
	var admins []int64
	if err := tx.Model(&database.User{}).Where("role_id = ? AND disabled = false", database.AdminRole).Pluck("id", &admins).Error; err != nil {
		return err
	}

	en := locale.For(locale.English)
	for _, admin := range admins {
		item := database.Notification{
			TargetType: notification.TargetAccount, TargetID: strconv.FormatInt(admin, 10),
			Kind: notification.KindAlert, Severity: notification.SeverityFailure,
			Message: &locale.Notification{Key: "plugin.fault", Name: id}, CreatedAt: time.Now().Unix(),
			Title: en.Text("notification.plugin.fault.title", id),
			Body:  en.Text("notification.plugin.fault.body"),
		}
		if err := storeNotification(tx, &item, false); err != nil {
			return err
		}
	}

	return nil
}
