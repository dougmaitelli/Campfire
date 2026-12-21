package repository

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PluginActions exposes only the declarations needed to choose a reviewed action.
type PluginActions struct {
	PluginID     string           `json:"plugin_id"`
	PluginName   string           `json:"plugin_name"`
	PluginDigest string           `json:"plugin_digest"`
	Actions      []plugins.Action `json:"actions"`
}

// Actions only lists enabled installations granted access to this server.
func (r *PluginRepository) Actions(ctx context.Context, server string) ([]PluginActions, error) {
	var rows []database.Plugin
	if err := pluginGrants(r.db.WithContext(ctx)).Where("g.server_id = ?", server).
		Select("plugins.id, plugins.digest, plugins.manifest").Order("plugins.id").Find(&rows).Error; err != nil {
		return nil, err
	}

	options := make([]PluginActions, 0, len(rows))
	for _, row := range rows {
		if len(row.Manifest.Actions) != 0 {
			options = append(options, PluginActions{PluginID: row.ID, PluginName: row.Manifest.Name, PluginDigest: row.Digest, Actions: row.Manifest.Actions})
		}
	}

	return options, nil
}

func pluginAdministrators(tx *gorm.DB) *gorm.DB {
	return tx.Model(&database.User{}).Select("1").Where("role_id = ? AND disabled = false", database.AdminRole)
}

// Queue admission, retries, invocation and host operations all require the
// initiating administrator to remain active. Events and webhooks have no actor.
func pluginRunAuthority(tx *gorm.DB) clause.Expr {
	return gorm.Expr("(plugin_runs.action_user_id = 0 OR EXISTS (?))", pluginAdministrators(tx).Where("users.id = plugin_runs.action_user_id"))
}

func actionGrant(tx *gorm.DB, id, server string) *gorm.DB {
	return pluginGrants(tx).Where("plugins.id = ? AND g.server_id = ?", id, server).Limit(1)
}

func actionTarget(tx *gorm.DB, id, server string, userID int64) (pluginTarget, error) {
	query := actionGrant(tx, id, server).Where("EXISTS (?)", pluginAdministrators(tx).Where("users.id = ?", userID))
	return readActionTarget(query)
}

func readActionTarget(query *gorm.DB) (pluginTarget, error) {
	var target pluginTarget

	err := query.Select("plugins.id, plugins.generation, plugins.digest, plugins.manifest, g.token AS grant_token").Find(&target).Error
	if err == nil && target.ID == "" {
		err = plugins.ErrConflict
	}

	return target, err
}

// RunAction queues a manual invocation against the reviewed installation and
// returns its invocation ID only after the transaction commits.
func (r *PluginRepository) RunAction(ctx context.Context, id, revision, server, action string, userID int64) (string, error) {
	var runID string

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		target, err := actionTarget(tx, id, server, userID)
		if err != nil {
			return err
		}

		if target.Generation != revision {
			return plugins.ErrConflict
		}

		runID = rand.Text()
		trigger := plugins.ActionTrigger{Mode: plugins.ActionManual, ActionID: action, Server: server, RunID: runID}

		return enqueueAction(tx, &target, &trigger, userID, time.Now().Unix())
	})
	if err != nil {
		return "", err
	}

	return runID, nil
}

func actionType(trigger *plugins.ActionTrigger) string {
	return string(trigger.Mode) + "." + trigger.ActionID
}

func enqueueAction(tx *gorm.DB, target *pluginTarget, trigger *plugins.ActionTrigger, userID, now int64) error {
	if (userID == 0) != (trigger.Mode == plugins.ActionWebhook) {
		return plugins.ErrConflict
	}

	if !trigger.Matches(target.Manifest) {
		// Only distinguish a malformed body for an authenticated, granted action.
		if trigger.Mode == plugins.ActionWebhook && target.Manifest.AllowsAction(trigger.ActionID, trigger.Mode) {
			return plugins.ErrInvalid
		}

		return plugins.ErrConflict
	}

	if trigger.Mode == plugins.ActionWebhook {
		accepted, err := recordWebhook(tx, target.ID, trigger.Webhook.DeliveryID, now)
		if err != nil || !accepted {
			return err
		}
	}

	var size pluginQueueSize
	if err := pluginQueueSizes(tx).Where("plugin_id = ?", target.ID).Find(&size).Error; err != nil {
		return err
	}

	if size.Active >= pluginQueueLimit {
		return plugins.ErrQueueFull
	}

	payload, err := json.Marshal(trigger)
	if err != nil {
		return err
	}

	row := database.PluginRun{
		PluginID: target.ID, Generation: target.Generation, Digest: target.Digest, GrantToken: target.GrantToken,
		ServerID: trigger.Server, EventID: "action:" + trigger.RunID, Type: actionType(trigger), Payload: payload, ActionUserID: userID,
		State: plugins.RunPending, CreatedAt: now, UpdatedAt: now, NextAttemptAt: now,
	}
	if trigger.ScheduleID != "" {
		row.ScheduleRunID = trigger.RunID
	}

	if err := tx.Create(&row).Error; err != nil {
		return err
	}

	if size.Total >= pluginHistoryLimit {
		return trimPluginHistory(tx, []string{target.ID})
	}

	return nil
}

func matchingActionTrigger(row database.PluginRun, manifest plugins.Manifest) plugins.Trigger {
	var trigger plugins.ActionTrigger
	if json.Unmarshal(row.Payload, &trigger) != nil || trigger.Server != row.ServerID || row.EventID != "action:"+trigger.RunID ||
		row.Type != actionType(&trigger) || (row.ActionUserID == 0) != (trigger.Mode == plugins.ActionWebhook) || !trigger.Matches(manifest) {
		return nil
	}

	if trigger.ScheduleID == "" && row.ScheduleRunID != "" || trigger.ScheduleID != "" && row.ScheduleRunID != trigger.RunID {
		return nil
	}

	return &trigger
}
