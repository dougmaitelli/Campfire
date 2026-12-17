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

func pluginQueue(tx *gorm.DB, pluginID string) (total, outstanding int, err error) {
	err = tx.Model(&database.PluginRun{}).Where("plugin_id = ?", pluginID).
		Select("COUNT(*), COUNT(CASE WHEN state IN ? THEN 1 END)", []string{"pending", "running", "sending", "uncertain"}).
		Row().Scan(&total, &outstanding)

	return total, outstanding, err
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
	}
	if err := pluginGrants(tx, event.ServerID).Select("plugins.id, plugins.generation, plugins.digest, plugins.manifest, g.token AS grant_token").Find(&targets).Error; err != nil {
		return err
	}

	var payload []byte

	trigger := plugins.EventTrigger{Event: event}
	for _, target := range targets {
		if !trigger.Matches(target.Manifest) {
			continue
		}

		total, outstanding, err := pluginQueue(tx, target.ID)
		if err != nil {
			return err
		}

		if outstanding >= pluginQueueLimit {
			continue
		}

		if payload == nil {
			// Producer IDs can be reused once game history expires. Bind the
			// plugin event ID to this occurrence without exposing the source
			// key or changing the identity used by built-in integrations.
			if event.Category == integrations.GameEvents {
				id := sha256.Sum256([]byte(event.ID + "\x00" + event.SourceKey))
				event.ID = "game:" + hex.EncodeToString(id[:])
			}

			payload, err = json.Marshal(event)
			if err != nil {
				return err
			}

			if len(payload) > 64<<10 {
				return nil
			}
		}

		run := database.PluginRun{
			PluginID: target.ID, Generation: target.Generation, Digest: target.Digest, GrantToken: target.GrantToken,
			ServerID: event.ServerID, EventID: event.ID, Type: event.Type, Payload: payload,
			State: "pending", CreatedAt: at.Unix(), UpdatedAt: at.Unix(), NextAttemptAt: at.Unix(),
		}

		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&run)
		if result.Error != nil {
			return result.Error
		}

		if result.RowsAffected == 0 || total < pluginHistoryLimit {
			continue
		}

		// Trim in batches; outstanding work (including ambiguous deliveries)
		// stays recoverable regardless of age. The unique index deduplicates
		// both active runs and the retained terminal history.
		old := tx.Model(&database.PluginRun{}).Select("id").Where("plugin_id = ? AND state IN ?", target.ID, []string{"delivered", "failed", "cancelled"}).
			Order("id").Limit(64)
		if err := tx.Where("id IN (?)", old).Delete(&database.PluginRun{}).Error; err != nil {
			return err
		}
	}

	return nil
}

// recoverPluginTrigger is also used for explicit operator retries. A retry can
// use a fresh approval only for the same package, scope and matching trigger.
func recoverPluginTrigger(tx *gorm.DB, row database.PluginRun, retry bool) (plugins.Trigger, string, error) {
	var trigger plugins.EventTrigger

	event := &trigger.Event
	if json.Unmarshal(row.Payload, event) != nil || event.ServerID != row.ServerID || event.ID != row.EventID || event.Type != row.Type {
		return nil, "", plugins.ErrConflict
	}

	var target database.Plugin

	query := pluginGrants(tx, row.ServerID).Select("plugins.generation, plugins.manifest").
		Where("plugins.id = ? AND plugins.digest = ? AND g.token = ?", row.PluginID, row.Digest, row.GrantToken)
	if !retry {
		query = query.Where("plugins.generation = ?", row.Generation)
	}

	if err := query.Limit(1).Find(&target).Error; err != nil {
		return nil, "", err
	}

	if target.Generation == "" || !trigger.Matches(target.Manifest) {
		return nil, "", plugins.ErrConflict
	}

	return &trigger, target.Generation, nil
}
