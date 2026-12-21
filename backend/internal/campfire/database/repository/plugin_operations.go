package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/execution"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

const pluginOperationCooldown = 5 * time.Minute

// ErrPluginOperationExpired rejects an operation that waited too long to be dispatched.
var ErrPluginOperationExpired = errors.New("plugin operation expired before dispatch")

// Commit the operation alongside the guest result. The activity worker, not
// the sandbox, owns dispatch and recovery once the request is accepted.
func queuePluginOperation(tx *gorm.DB, w plugins.Work, action model.ServerAction, row *database.PluginRun, now int64) error {
	permission := plugins.ServerActionPermission(action)
	if permission == "" {
		return plugins.ErrInvalid
	}

	row.ServerAction = action
	row.ServerActionOutcome = plugins.ActionDenied

	var target struct {
		Manifest       plugins.Manifest `gorm:"serializer:json"`
		OperationToken string
		Digest         string
		UserID         int64
		Username       string
		ServerName     string
	}

	// Direct invocations cannot borrow the approving administrator's power
	// or backup access. Other triggers continue to execute as the approver.
	query := authorizedPlugin(tx, w)
	actor := pluginAdministrators(tx).Where("users.id = plugins.approved_by")

	var required model.PermissionID

	if directPluginAction(row) {
		query = query.Where("EXISTS (?)", actor)
		actor = pluginActors(tx, accessperm.Action(action)).Where("users.id = ?", row.ActionUserID)
		required = accessperm.ServerPluginsRun
	}

	if err := query.Joins("JOIN users actor ON actor.id = (?)", actor.Select("users.id")).
		Select("plugins.manifest, g.operation_token, plugins.digest, s.name AS server_name, actor.id AS user_id, actor.username").
		Limit(1).Find(&target).Error; err != nil {
		return err
	}

	if target.Username == "" || target.OperationToken == "" || !target.Manifest.Allows(permission) {
		return nil
	}

	// Use execution history, not plugin history: uninstalling the plugin or
	// switching plugins must not bypass the server's cooldown. Start the
	// window at completion so a slow backup cannot trigger another immediately.
	var recent database.ScheduleRun
	if err := tx.Select("id").Where("server_id = ? AND plugin_id <> '' AND action <> ?", w.ServerID, database.ScheduleActionPlugin).
		Where("finished_at = 0 OR finished_at > ?", time.Unix(now, 0).Add(-pluginOperationCooldown).Unix()).Limit(1).Find(&recent).Error; err != nil {
		return err
	}

	if recent.ID != "" {
		row.ServerActionOutcome = plugins.ActionCooldown
		return nil
	}

	run := database.ScheduleRun{
		ID: rand.Text(), State: execution.Queued, Action: row.ServerAction, CreatedAt: now,
		ServerID: w.ServerID, ServerName: target.ServerName, UserID: target.UserID, Username: target.Username,
		PluginID: w.PluginID, PluginDigest: target.Digest, PluginOperationToken: target.OperationToken,
		AuthorizationPermission: required,
	}
	if err := tx.Create(&run).Error; err != nil {
		return err
	}

	row.ServerActionOutcome = plugins.ActionAccepted
	row.OperationID = run.ID

	return nil
}

// ClaimPluginOperation fences concurrent polls before any RPC. A crash after
// this transition is handled as an interrupted dispatch, never replayed.
func (r *ActivityRepository) ClaimPluginOperation(ctx context.Context, run *database.ScheduleRun) (bool, error) {
	now := time.Now().Unix()

	result := r.db.WithContext(ctx).Model(&database.ScheduleRun{}).
		Where("id = ? AND state = ? AND plugin_id <> '' AND action <> ?", run.ID, execution.Queued, database.ScheduleActionPlugin).
		Updates(map[string]any{"state": execution.Dispatching, "started_at": now})
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}

	run.State, run.StartedAt = execution.Dispatching, now

	return true, nil
}

// RequeuePluginOperation releases a claim only when the mutation was definitely
// not sent. Keep the original creation time, approval and polling order.
func (r *ActivityRepository) RequeuePluginOperation(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Model(&database.ScheduleRun{}).
		Where("id = ? AND state = ? AND plugin_id <> '' AND action <> ?", id, execution.Dispatching, database.ScheduleActionPlugin).
		Updates(map[string]any{"state": execution.Queued, "started_at": 0}).Error
}

// CheckPluginOperation requires the exact approval that admitted the request.
// A disable/re-enable or removal and re-grant invalidates the queued operation.
func (r *ActivityRepository) CheckPluginOperation(ctx context.Context, run database.ScheduleRun) error {
	if time.Since(time.Unix(run.CreatedAt, 0)) >= pluginOperationCooldown {
		return ErrPluginOperationExpired
	}

	tx := r.db.WithContext(ctx)
	query := pluginGrants(tx).Select("plugins.id").
		Where("plugins.id = ? AND g.operation_token = ? AND plugins.digest = ? AND g.server_id = ?",
			run.PluginID, run.PluginOperationToken, run.PluginDigest, run.ServerID).
		Where("EXISTS (?)", pluginAdministrators(tx).Where("users.id = plugins.approved_by"))

	if run.AuthorizationPermission == accessperm.ServerPluginsRun {
		// Both grants must coexist in this snapshot, even if they come from
		// different roles or changed since the service's native access check.
		query = query.
			Where("EXISTS (?)", pluginActors(tx, accessperm.ServerPluginsRun).Where("users.id = ?", run.UserID)).
			Where("EXISTS (?)", pluginActors(tx, accessperm.Action(run.Action)).Where("users.id = ?", run.UserID))
	} else {
		query = query.Where("plugins.approved_by = ?", run.UserID)
	}

	var current database.Plugin
	if err := query.Limit(1).Find(&current).Error; err != nil {
		return err
	}

	if current.ID == "" {
		return ErrAccessDenied
	}

	return nil
}
