package repository

import (
	"crypto/rand"
	"maps"
	"slices"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func withPluginScope(tx *gorm.DB) *gorm.DB {
	return tx.Preload("Grants", func(scope *gorm.DB) *gorm.DB {
		return scope.Order("position")
	})
}

// The same live grant gates enqueue, execution, recovery and guest capabilities.
func pluginGrants(tx *gorm.DB) *gorm.DB {
	return tx.Model(&database.Plugin{}).
		Joins("JOIN plugin_grants g ON g.plugin_id = plugins.id").
		Joins("JOIN servers s ON s.id = g.server_id").
		Where("plugins.state = ? AND s.deletion_pending = ?", plugins.Enabled, false)
}

// A run may only use the exact package and uninterrupted grant that queued it.
func pluginRunGrants(tx *gorm.DB) *gorm.DB {
	return pluginGrants(tx).Joins(`JOIN plugin_runs ON plugin_runs.plugin_id = plugins.id AND plugin_runs.digest = plugins.digest
		AND plugin_runs.server_id = g.server_id AND plugin_runs.grant_token = g.token`).Where(pluginRunAuthority(tx))
}

func savePluginScope(tx *gorm.DB, current database.Plugin, item plugins.Installation) error {
	changed := !slices.EqualFunc(current.Grants, item.ServerIDs, func(grant database.PluginGrant, id string) bool {
		return grant.ServerID == id
	})
	if changed && (current.State == plugins.Enabled) != (item.State == plugins.Enabled) {
		return plugins.ErrConflict
	}

	if !changed && item.State != plugins.Enabled {
		return nil
	}

	var count int64
	if err := tx.Model(&database.Server{}).Where("id IN ? AND deletion_pending = ?", item.ServerIDs, false).Count(&count).Error; err != nil {
		return err
	}

	if count != int64(len(item.ServerIDs)) {
		return plugins.ErrScope
	}

	if !changed {
		// Enabling cannot also change server assignments. Stamp every existing
		// grant with this approval, but keep the stamp on live settings edits.
		if current.State != plugins.Enabled && item.Manifest.AllowsServerActions() {
			return tx.Model(&database.PluginGrant{}).Where("plugin_id = ?", current.ID).Update("operation_token", item.Generation).Error
		}

		return nil
	}

	if err := tx.Where("plugin_id = ?", current.ID).Delete(&database.PluginGrant{}).Error; err != nil {
		return err
	}

	previous := make(map[string]*database.PluginGrant, len(current.Grants))
	for i := range current.Grants {
		grant := &current.Grants[i]
		previous[grant.ServerID] = grant
	}

	grants := make([]database.PluginGrant, len(item.ServerIDs))
	for i, server := range item.ServerIDs {
		grant := &grants[i]
		grant.PluginID, grant.ServerID, grant.Position = current.ID, server, i

		if old := previous[server]; old != nil {
			grant.Token, grant.OperationToken = old.Token, old.OperationToken

			delete(previous, server)
		} else {
			grant.Token = rand.Text()
			grant.OperationToken = item.Generation
		}
	}

	if len(previous) != 0 {
		if err := clearFailedPluginPayloads(tx.Where("plugin_id = ? AND server_id IN ?", current.ID, slices.Collect(maps.Keys(previous)))); err != nil {
			return err
		}
	}

	if len(grants) == 0 {
		return nil
	}

	return tx.Create(&grants).Error
}

// Failed runs retain private input only for retry under the original grant.
// Removing that grant is permanent; disabling the plugin alone is not.
func clearFailedPluginPayloads(runs *gorm.DB) error {
	return runs.Model(&database.PluginRun{}).Where("state = ? AND payload IS NOT NULL", plugins.RunFailed).
		UpdateColumn("payload", nil).Error
}

// Revoke the scope before the destructive RPC. Returning only grants actually
// removed makes retries idempotent, including the final server deletion.
func revokeServerPlugins(tx *gorm.DB, server string) error {
	var grants []database.PluginGrant

	result := tx.Clauses(clause.Returning{Columns: []clause.Column{{Name: "plugin_id"}}}).
		Where("server_id = ?", server).Delete(&grants)
	if result.Error != nil || len(grants) == 0 {
		return result.Error
	}

	now := time.Now().Unix()

	ids := make([]string, len(grants))
	for i, grant := range grants {
		ids[i] = grant.PluginID
	}

	if err := rotatePluginGenerations(tx, ids, now); err != nil {
		return err
	}

	if err := clearFailedPluginPayloads(tx.Where("server_id = ?", server)); err != nil {
		return err
	}

	if err := pauseSchedules(tx.Where("server_id = ? AND action = ?", server, database.ScheduleActionPlugin)); err != nil {
		return err
	}

	return cancelPluginRuns(tx, revocablePluginRuns(tx).Where("server_id = ?", server), now)
}

// A change outside the plugin editor must also fence pending login callbacks.
func rotatePluginGenerations(tx *gorm.DB, ids []string, now int64) error {
	if err := revokePluginLogins(tx, ids...); err != nil {
		return err
	}

	for _, id := range ids {
		if err := tx.Model(&database.Plugin{}).Where("id = ?", id).
			Updates(map[string]any{"generation": rand.Text(), "updated_at": now}).Error; err != nil {
			return err
		}
	}

	return nil
}

func revocablePluginRuns(tx *gorm.DB) *gorm.DB {
	return tx.Model(&database.PluginRun{}).Where("state IN ?", plugins.ActiveStates())
}

// Keep work under uninterrupted grants, even if the server list was reordered.
// After the first possible write, revocation must not permit replay.
func revokePlugin(tx *gorm.DB, id string, now int64, keepGranted bool) (string, error) {
	if err := revokePluginLogins(tx, id); err != nil {
		return "", err
	}

	schedules := tx.Where("plugin_id = ?", id)

	runs := revocablePluginRuns(tx).Where("plugin_id = ?", id)
	if keepGranted {
		schedules = schedules.Where(`NOT EXISTS (SELECT 1 FROM plugin_grants g WHERE g.plugin_id = schedules.plugin_id
			AND g.server_id = schedules.server_id)`)
		runs = runs.Where(`NOT EXISTS (SELECT 1 FROM plugin_grants g WHERE g.plugin_id = plugin_runs.plugin_id
			AND g.server_id = plugin_runs.server_id AND g.token = plugin_runs.grant_token)`)
	}

	if err := pauseSchedules(schedules); err != nil {
		return "", err
	}

	var active database.PluginRun
	if err := runs.Session(&gorm.Session{}).Select("lease").Where("lease <> ''").Limit(1).Find(&active).Error; err != nil {
		return "", err
	}

	return active.Lease, cancelPluginRuns(tx, runs, now)
}

func cancelPluginRuns(tx, runs *gorm.DB, now int64) error {
	var revoked []struct {
		ScheduleRunID string
		State         plugins.RunState
	}

	result := runs.Table("plugin_runs").Model(&revoked).Clauses(clause.Returning{Columns: []clause.Column{{Name: "schedule_run_id"}, {Name: "state"}}}).Updates(map[string]any{
		"error":   gorm.Expr("CASE WHEN state = ? THEN ? ELSE '' END", plugins.RunSending, plugins.RequestFailed),
		"state":   gorm.Expr("CASE WHEN state = ? THEN ? ELSE ? END", plugins.RunSending, plugins.RunFailed, plugins.RunCancelled),
		"payload": nil, "lease": "", "next_attempt_at": 0, "updated_at": now,
	})
	if result.Error != nil {
		return result.Error
	}

	var cancelled, failed []string

	for _, run := range revoked {
		if run.ScheduleRunID == "" {
			continue
		}

		if run.State == plugins.RunFailed {
			failed = append(failed, run.ScheduleRunID)
		} else {
			cancelled = append(cancelled, run.ScheduleRunID)
		}
	}

	if err := finishPluginExecutions(tx, cancelled, plugins.RunCancelled, "", now); err != nil {
		return err
	}

	return finishPluginExecutions(tx, failed, plugins.RunFailed, plugins.RequestFailed, now)
}
