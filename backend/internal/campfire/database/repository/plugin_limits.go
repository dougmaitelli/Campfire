package repository

import (
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
)

const (
	pluginQueueLimit        = 256
	pluginAutomationReserve = 64
	pluginAdmissionWindow   = int64(time.Minute / time.Second)
	pluginWebhooksPerMinute = 30
	pluginManualPerMinute   = 10
)

func directPluginAction(row *database.PluginRun) bool {
	return row.ActionUserID != 0 && row.ScheduleRunID == ""
}

func pluginQueueAtCapacity(active int, direct bool) bool {
	return active >= pluginQueueLimit || direct && active >= pluginQueueLimit-pluginAutomationReserve
}

// The serialized enqueue transaction charges only accepted direct runs. Neither
// changing servers nor pruning activity resets the caller's installation budget.
func recordManualAction(tx *gorm.DB, pluginID string, userID int64, runID string, now int64) error {
	since := now - pluginAdmissionWindow

	var recent int64
	if err := tx.Model(&database.PluginManualReceipt{}).
		Where("plugin_id = ? AND user_id = ? AND accepted_at > ?", pluginID, userID, since).Count(&recent).Error; err != nil {
		return err
	}

	if recent >= pluginManualPerMinute {
		return plugins.ErrManualLimit
	}

	if err := pruneManualReceipts(tx, since, pluginTrimBatch).Error; err != nil {
		return err
	}

	return tx.Create(&database.PluginManualReceipt{RunID: runID, PluginID: pluginID, UserID: userID, AcceptedAt: now}).Error
}

func pruneManualReceipts(tx *gorm.DB, since int64, batch int) *gorm.DB {
	old := tx.Model(&database.PluginManualReceipt{}).Select("run_id").
		Where("accepted_at <= ?", since).Order("accepted_at").Limit(batch)

	return tx.Where("run_id IN (?)", old).Delete(&database.PluginManualReceipt{})
}
