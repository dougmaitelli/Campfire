package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/execution"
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
		ApprovedBy     int64
		Username       string
		ServerName     string
	}

	admin := pluginAdministrators(tx).Select("username").Where("users.id = plugins.approved_by")
	if err := authorizedPlugin(tx, w).
		Select("plugins.manifest, g.operation_token, plugins.digest, plugins.approved_by, s.name AS server_name, (?) AS username", admin).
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
		ServerID: w.ServerID, ServerName: target.ServerName, UserID: target.ApprovedBy, Username: target.Username,
		PluginID: w.PluginID, PluginDigest: target.Digest, PluginOperationToken: target.OperationToken,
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

	var current database.Plugin
	if err := pluginGrants(r.db.WithContext(ctx)).Select("plugins.id").
		Where("plugins.id = ? AND g.operation_token = ? AND plugins.digest = ? AND plugins.approved_by = ? AND g.server_id = ?",
			run.PluginID, run.PluginOperationToken, run.PluginDigest, run.UserID, run.ServerID).Limit(1).Find(&current).Error; err != nil {
		return err
	}

	if current.ID == "" {
		return ErrAccessDenied
	}

	return nil
}
