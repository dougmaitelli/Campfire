package repository

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
	"time"

	"campfire/internal/campfire/database"
	accessperm "campfire/internal/campfire/permissions"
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

// ManualPluginActions exposes no settings, credentials or other trigger modes.
type ManualPluginActions struct {
	PluginID   string               `json:"plugin_id"`
	PluginName string               `json:"plugin_name"`
	Revision   string               `json:"revision"`
	Actions    []ManualPluginAction `json:"actions"`
}

// ManualPluginAction is the public description shown before a direct invocation.
type ManualPluginAction struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ManualActions checks server access and installation grants in one snapshot.
func (r *PluginRepository) ManualActions(ctx context.Context, server string, userID int64) ([]ManualPluginActions, error) {
	tx := r.db.WithContext(ctx)

	var rows []database.Plugin
	if err := pluginGrants(tx).Where("g.server_id = ?", server).
		Where("EXISTS (?)", pluginActors(tx, accessperm.ServerPluginsRun).Where("users.id = ?", userID)).
		Select("plugins.id, plugins.generation, plugins.manifest").Order("plugins.id").Find(&rows).Error; err != nil {
		return nil, err
	}

	options := make([]ManualPluginActions, 0, len(rows))
	for _, row := range rows {
		item := ManualPluginActions{PluginID: row.ID, PluginName: row.Manifest.Name, Revision: row.Generation}
		for _, action := range row.Manifest.Actions {
			if slices.Contains(action.Triggers, plugins.ActionManual) {
				item.Actions = append(item.Actions, ManualPluginAction{ID: action.ID, Name: action.Name, Description: action.Description})
			}
		}

		if len(item.Actions) != 0 {
			options = append(options, item)
		}
	}

	return options, nil
}

// pluginActors is correlated with the server in pluginGrants. Direct and
// platform-role grants combine; neither overrides ownership or admin access.
func pluginActors(tx *gorm.DB, permission accessperm.ID) *gorm.DB {
	grants := tx.Model(&database.ServerAccessGrant{}).Select("1").
		Joins("JOIN role_permissions rp ON rp.role_id = server_access_grants.access_role_id").
		Where("server_access_grants.server_id = s.id AND rp.permission = ?", permission).
		Where("server_access_grants.user_id = users.id OR server_access_grants.role_id = users.role_id")

	return tx.Model(&database.User{}).Select("1").Where("users.disabled = false").
		Where("users.role_id = ? OR users.id = s.owner_user_id OR EXISTS (?)", database.AdminRole, grants)
}

func pluginAdministrators(tx *gorm.DB) *gorm.DB {
	return tx.Model(&database.User{}).Select("1").Where("role_id = ? AND disabled = false", database.AdminRole)
}

// Every lease and host capability checks the original actor. Run now on a
// schedule is still an administrator operation, even with a manual trigger.
func pluginRunAuthority(tx *gorm.DB) clause.Expr {
	actor := pluginActors(tx, accessperm.ServerPluginsRun).
		Where("users.id = plugin_runs.action_user_id").
		Where("plugin_runs.schedule_run_id = '' OR users.role_id = ?", database.AdminRole)

	return gorm.Expr("(plugin_runs.action_user_id = 0 OR EXISTS (?))", actor)
}

func actionGrant(tx *gorm.DB, id, server string) *gorm.DB {
	return pluginGrants(tx).Where("plugins.id = ? AND g.server_id = ?", id, server).Limit(1)
}

const actionTargetColumns = "plugins.id, plugins.generation, plugins.digest, plugins.manifest, g.token AS grant_token"

func readActionTarget(query *gorm.DB) (pluginTarget, error) {
	var target pluginTarget

	err := query.Select(actionTargetColumns).Find(&target).Error
	if err == nil && target.ID == "" {
		err = plugins.ErrConflict
	}

	return target, err
}

// PluginRunAuditTarget resolves a rejected invocation without recording
// arbitrary path values or loading plugin settings and secret references.
func (r *ActivityRepository) PluginRunAuditTarget(ctx context.Context, id, server, action string) (string, error) {
	tx := r.db.WithContext(ctx)

	var query *gorm.DB
	if server == "" {
		query = tx.Model(&database.Plugin{}).Where("id = ?", id)
	} else {
		query = actionGrant(tx, id, server)
	}

	var row database.Plugin
	if err := query.Select("plugins.id, plugins.manifest").Find(&row).Error; err != nil || row.ID == "" {
		return "", err
	}

	target := "plugin:" + row.ID
	if server != "" {
		target = "server:" + server + " " + target
	}

	if row.Manifest.AllowsAction(action, plugins.ActionManual) {
		target += " action:" + action
	}

	return target, nil
}

// RunAction queues a manual invocation against the reviewed installation and
// returns its invocation ID only after the transaction commits.
func (r *PluginRepository) RunAction(ctx context.Context, id, revision, server, action string, userID int64) (string, error) {
	var runID string

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		// Record the caller's role at admission so later role changes cannot
		// turn a delegated result into an installation health signal.
		actor := pluginActors(tx, accessperm.ServerPluginsRun).Where("users.id = ?", userID).Select("users.role_id")

		var target pluginTarget
		if err := actionGrant(tx, id, server).Select(actionTargetColumns+", (?) AS caller_role", actor).Find(&target).Error; err != nil {
			return err
		}

		if target.CallerRole == 0 {
			return plugins.ErrConflict
		}

		if target.Generation != revision {
			return plugins.ErrRevision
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

	direct := trigger.Mode == plugins.ActionManual && trigger.ScheduleID == ""
	if pluginQueueAtCapacity(size.Active, direct) {
		return plugins.ErrQueueFull
	}

	if direct {
		if err := recordManualAction(tx, target.ID, userID, trigger.RunID, now); err != nil {
			return err
		}
	}

	payload, err := json.Marshal(trigger)
	if err != nil {
		return err
	}

	row := database.PluginRun{
		PluginID: target.ID, Generation: target.Generation, Digest: target.Digest, GrantToken: target.GrantToken,
		ServerID: trigger.Server, EventID: "action:" + trigger.RunID, Type: actionType(trigger), Payload: payload, ActionUserID: userID,
		Delegated: direct && target.CallerRole != database.AdminRole,
		State:     plugins.RunPending, CreatedAt: now, UpdatedAt: now, NextAttemptAt: now,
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
