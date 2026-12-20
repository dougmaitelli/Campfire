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
	pluginTrimBatch    = 64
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

// RETURNING omits duplicates and need not follow input order. Scan into a
// separate column so GORM cannot confuse input IDs with successful inserts.
type queuedPluginRun struct {
	database.PluginRun
	InsertedPluginID string `gorm:"->;-:migration"`
}

type pluginTarget struct {
	database.Plugin
	GrantToken string
	matched    bool
}

// Only a publisher scoped to one serialized source transaction may reuse
// routes. Match filters per event, but load each grant and queue size once.
type pluginRoutes struct {
	server  string
	targets []pluginTarget
	sizes   map[string]pluginQueueSize
}

func (r *pluginRoutes) match(tx *gorm.DB, event integrations.Event) (int, error) {
	if r.server != event.ServerID {
		*r = pluginRoutes{server: event.ServerID}
		if err := pluginGrants(tx, event.ServerID).Select("plugins.id, plugins.generation, plugins.digest, plugins.manifest, g.token AS grant_token").Find(&r.targets).Error; err != nil {
			return 0, err
		}
	}

	trigger := plugins.EventTrigger{Event: event}

	var missing []string

	count := 0

	for i := range r.targets {
		target := &r.targets[i]
		size, known := r.sizes[target.ID]
		target.matched = size.Outstanding < pluginQueueLimit && trigger.Matches(target.Manifest)

		if target.matched {
			count++

			if !known {
				missing = append(missing, target.ID)
			}
		}
	}

	if len(missing) == 0 {
		return count, nil
	}

	var sizes []pluginQueueSize
	if err := tx.Model(&database.PluginRun{}).Where("plugin_id IN ?", missing).
		Select("plugin_id, COUNT(*) AS total, COUNT(CASE WHEN state IN ? THEN 1 END) AS outstanding", outstandingPluginStates).
		Group("plugin_id").Find(&sizes).Error; err != nil {
		return 0, err
	}

	if r.sizes == nil {
		r.sizes = make(map[string]pluginQueueSize, len(r.targets))
	}

	for _, id := range missing {
		r.sizes[id] = pluginQueueSize{}
	}

	for _, size := range sizes {
		r.sizes[size.PluginID] = size
		if size.Outstanding >= pluginQueueLimit {
			count--
		}
	}

	return count, nil
}

// A slow consumer loses new events at its own limit, never another plugin's
// or a built-in's.
func (r *pluginRoutes) enqueue(tx *gorm.DB, event integrations.Event, at time.Time) error {
	if event.Attachment != nil {
		return nil
	}

	count, err := r.match(tx, event)
	if err != nil || count == 0 {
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

	runs := make([]queuedPluginRun, 0, count)
	now := at.Unix()

	for i := range r.targets {
		target := &r.targets[i]

		if !target.matched || r.sizes[target.ID].Outstanding >= pluginQueueLimit {
			continue
		}

		runs = append(runs, queuedPluginRun{PluginRun: database.PluginRun{
			PluginID: target.ID, Generation: target.Generation, Digest: target.Digest, GrantToken: target.GrantToken,
			ServerID: event.ServerID, EventID: event.ID, Type: event.Type, Payload: payload,
			State: "pending", CreatedAt: now, UpdatedAt: now, NextAttemptAt: now,
		}})
	}

	result := tx.Table("plugin_runs").Clauses(clause.OnConflict{DoNothing: true},
		clause.Returning{Columns: []clause.Column{{Name: "plugin_id", Alias: "inserted_plugin_id"}}}).Create(&runs)
	if result.Error != nil {
		return result.Error
	}

	var trim []string

	for i := range result.RowsAffected {
		id := runs[i].InsertedPluginID
		size := r.sizes[id]
		size.Total++
		size.Outstanding++

		if size.Total > pluginHistoryLimit {
			// At most 256 of 1,025 rows are outstanding, so a full batch
			// of terminal rows is always available.
			trim = append(trim, id)
			size.Total -= pluginTrimBatch
		}

		r.sizes[id] = size
	}

	if len(trim) == 0 {
		return nil
	}

	return trimPluginHistory(tx, trim)
}

// Rank terminal rows separately so outstanding work (including ambiguous
// deliveries) is never discarded.
func trimPluginHistory(tx *gorm.DB, ids []string) error {
	terminal := tx.Model(&database.PluginRun{}).
		Select("id, ROW_NUMBER() OVER (PARTITION BY plugin_id ORDER BY updated_at, id) AS position").
		Where("plugin_id IN ? AND state IN ?", ids, []string{"delivered", "failed", "cancelled"})
	old := tx.Table("(?) AS history", terminal).Select("id").Where("position <= ?", pluginTrimBatch)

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
