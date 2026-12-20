package repository

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/integrations"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	pluginQueueLimit   = 256
	pluginHistoryLimit = 1024
)

// The same live grant gates enqueue, execution, recovery and guest capabilities.
func pluginGrants(tx *gorm.DB, server string) *gorm.DB {
	return tx.Model(&database.Plugin{}).
		Joins("JOIN plugin_grants g ON g.plugin_id = plugins.id").
		Joins("JOIN servers s ON s.id = g.server_id").
		Where("plugins.state = ? AND g.server_id = ? AND s.deletion_pending = ?", "enabled", server, false)
}

var outstandingPluginStates = []string{"pending", "running", "sending", "uncertain"}

type pluginQueueSize struct {
	PluginID    string
	Total       int
	Outstanding int
}

// Only queues large enough to hit either limit need an entry. Missing rows
// (including installations with no history) have capacity.
func pluginQueueLimits(tx *gorm.DB, ids []string) (full map[string]bool, trim []string, err error) {
	var sizes []pluginQueueSize

	err = tx.Model(&database.PluginRun{}).Where("plugin_id IN ?", ids).
		Select("plugin_id, COUNT(*) AS total, COUNT(CASE WHEN state IN ? THEN 1 END) AS outstanding", outstandingPluginStates).
		Group("plugin_id").Having("COUNT(*) >= ?", min(pluginQueueLimit, pluginHistoryLimit)).Find(&sizes).Error
	if err != nil {
		return nil, nil, err
	}

	for _, size := range sizes {
		switch {
		case size.Outstanding >= pluginQueueLimit:
			if full == nil {
				full = make(map[string]bool)
			}

			full[size.PluginID] = true
		case size.Total >= pluginHistoryLimit:
			trim = append(trim, size.PluginID)
		}
	}

	return full, trim, nil
}

// routePluginEvent shares the publisher's source transaction. A slow consumer
// loses new events at its own limit, never another plugin's or a built-in's.
func routePluginEvent(tx *gorm.DB, event integrations.Event, at time.Time) error {
	if event.Attachment != nil {
		return nil
	}

	var targets []struct {
		database.Plugin
		GrantToken string
		matched    bool
	}
	if err := pluginGrants(tx, event.ServerID).Select("plugins.id, plugins.generation, plugins.digest, plugins.manifest, g.token AS grant_token").Find(&targets).Error; err != nil {
		return err
	}

	trigger := plugins.EventTrigger{Event: event}
	ids := make([]string, 0, len(targets))

	for i := range targets {
		target := &targets[i]
		target.matched = trigger.Matches(target.Manifest)

		if target.matched {
			ids = append(ids, target.ID)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	full, trim, err := pluginQueueLimits(tx, ids)
	if err != nil || len(full) == len(ids) {
		return err
	}

	// Producer IDs can be reused once game history expires. Bind the plugin
	// event ID to this occurrence without exposing the source key.
	if event.Category == integrations.GameEvents {
		id := sha256.Sum256([]byte(event.ID + "\x00" + event.SourceKey))
		event.ID = "game:" + hex.EncodeToString(id[:])
	}

	payload, err := json.Marshal(event)
	if err != nil || len(payload) > 64<<10 {
		return err
	}

	runs := make([]database.PluginRun, 0, len(ids)-len(full))
	now := at.Unix()

	for i := range targets {
		target := &targets[i]
		if !target.matched || full[target.ID] {
			continue
		}

		runs = append(runs, database.PluginRun{
			PluginID: target.ID, Generation: target.Generation, Digest: target.Digest, GrantToken: target.GrantToken,
			ServerID: event.ServerID, EventID: event.ID, Type: event.Type, Payload: payload,
			State: "pending", CreatedAt: now, UpdatedAt: now, NextAttemptAt: now,
		})
	}

	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&runs)
	if result.Error != nil || result.RowsAffected == 0 || len(trim) == 0 {
		return result.Error
	}

	return trimPluginHistory(tx, trim)
}

// A mixed batch can insert for one plugin but deduplicate another. Trim only
// histories that crossed the limit, ranking terminal rows separately so that
// outstanding work (including ambiguous deliveries) is never discarded.
func trimPluginHistory(tx *gorm.DB, ids []string) error {
	over := tx.Model(&database.PluginRun{}).Select("plugin_id").Where("plugin_id IN ?", ids).
		Group("plugin_id").Having("COUNT(*) > ?", pluginHistoryLimit)
	terminal := tx.Model(&database.PluginRun{}).
		Select("id, ROW_NUMBER() OVER (PARTITION BY plugin_id ORDER BY id) AS position").
		Where("plugin_id IN (?) AND state IN ?", over, []string{"delivered", "failed", "cancelled"})
	old := tx.Table("(?) AS history", terminal).Select("id").Where("position <= ?", 64)

	return tx.Where("id IN (?)", old).Delete(&database.PluginRun{}).Error
}

// recoverPluginTrigger is also used for explicit operator retries. A retry can
// use a fresh approval only for the same package, scope and matching trigger.
func recoverPluginTrigger(tx *gorm.DB, row database.PluginRun) (plugins.Trigger, string, error) {
	var trigger plugins.EventTrigger

	event := &trigger.Event
	if json.Unmarshal(row.Payload, event) != nil || event.ServerID != row.ServerID || event.ID != row.EventID || event.Type != row.Type {
		return nil, "", plugins.ErrConflict
	}

	var target database.Plugin

	err := pluginGrants(tx, row.ServerID).Select("plugins.generation, plugins.manifest").
		Where("plugins.id = ? AND plugins.digest = ? AND g.token = ?", row.PluginID, row.Digest, row.GrantToken).
		Limit(1).Find(&target).Error
	if err != nil {
		return nil, "", err
	}

	if target.Generation == "" || !trigger.Matches(target.Manifest) {
		return nil, "", plugins.ErrConflict
	}

	return &trigger, target.Generation, nil
}
