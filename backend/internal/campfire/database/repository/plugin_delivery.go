package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

const (
	pluginLeaseSeconds = 45
	pluginMaxAttempts  = 3
)

// A busy plugin is excluded until its lease is explicitly finished or
// recovered. Work for unrelated installations can proceed concurrently.
func duePluginRun(db *gorm.DB, now int64) *gorm.DB {
	return db.Model(&database.PluginRun{}).
		Where("state IN ? AND next_attempt_at <= ?", plugins.ActiveStates(), now).
		Where(`state <> ? OR NOT EXISTS (
			SELECT 1 FROM plugin_runs busy WHERE busy.plugin_id = plugin_runs.plugin_id
			AND busy.state IN ?)`, plugins.RunPending, plugins.LeasedStates()).
		Order("next_attempt_at, id").Limit(1)
}

// Claim reports progress even when recovery closes a due run.
// Only an empty queue should put the delivery slot to sleep.
func (r *PluginRepository) Claim(ctx context.Context) (*plugins.Work, bool, error) {
	// Avoid taking the panel write lock on idle worker polls. The candidate
	// is selected again under the lock, including the per-installation gate.
	db := r.db.WithContext(ctx)

	var candidate database.PluginRun
	if err := duePluginRun(db, time.Now().Unix()).Select("id").Find(&candidate).Error; err != nil || candidate.ID == 0 {
		return nil, false, err
	}

	var work *plugins.Work

	progressed := false

	err := database.Transaction(db, func(tx *gorm.DB) error {
		now := time.Now().Unix()

		var row database.PluginRun
		if err := duePluginRun(tx, now).Find(&row).Error; err != nil || row.ID == 0 {
			return err
		}

		progressed = true

		// A revoked grant is not an execution failure, even on the last attempt.
		trigger, _, err := recoverPluginTrigger(tx, row)
		if errors.Is(err, plugins.ErrConflict) {
			return cancelPluginRuns(tx, tx.Where("id = ?", row.ID), now)
		}

		if err != nil {
			return err
		}

		// A process may have died after sending a request or writing storage.
		// Recovery cannot safely repeat either operation.
		if row.State == plugins.RunSending {
			_, err := finishPluginRun(tx, &row, plugins.RunFailed, plugins.RequestFailed, now)
			return err
		}

		if row.Attempts >= pluginMaxAttempts {
			_, err := finishPluginRun(tx, &row, plugins.RunFailed, "plugin.execution_failed", now)
			return err
		}

		lease, revision := rand.Text(), rand.Text()
		if err := tx.Model(&row).Updates(map[string]any{
			"state": plugins.RunRunning, "lease": lease, "revision": revision, "next_attempt_at": now + pluginLeaseSeconds,
			"attempts": row.Attempts + 1, "updated_at": now, "error": "",
		}).Error; err != nil {
			return err
		}

		work = &plugins.Work{
			Run: plugins.Run{ID: row.ID, Revision: revision, EventID: row.EventID, ServerID: row.ServerID, Type: row.Type,
				State: row.State, Attempts: row.Attempts, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt},
			PluginID: row.PluginID, Generation: row.Generation, Lease: lease, Trigger: trigger,
		}

		return nil
	})
	if err != nil {
		return nil, false, err
	}

	return work, progressed, nil
}

func pluginLease(tx *gorm.DB, w plugins.Work, now int64) *gorm.DB {
	return tx.Model(&database.PluginRun{}).
		Where("id = ? AND plugin_id = ? AND generation = ? AND server_id = ?", w.ID, w.PluginID, w.Generation, w.ServerID).
		Where("lease = ? AND state IN ? AND next_attempt_at > ?", w.Lease, plugins.LeasedStates(), now)
}

// A configuration revision can change without revoking this server. Bind
// execution to the original grant token, including after removal and re-add.
func authorizedPlugin(tx *gorm.DB, w plugins.Work) *gorm.DB {
	lease := pluginLease(tx, w, time.Now().Unix()).Select("1").
		Where("plugin_runs.digest = plugins.digest AND plugin_runs.grant_token = g.token").
		Where(pluginRunAuthority(tx))

	return pluginGrants(tx).Where("plugins.id = ? AND g.server_id = ? AND EXISTS (?)", w.PluginID, w.ServerID, lease)
}

// Invocation reads credentials and code references only for a current claim.
func (r *PluginRepository) Invocation(ctx context.Context, w plugins.Work) (plugins.Installation, error) {
	var row database.Plugin
	if err := authorizedPlugin(r.db.WithContext(ctx), w).Limit(1).Find(&row).Error; err != nil {
		return plugins.Installation{}, err
	}

	if row.ID == "" || w.Trigger == nil || w.Trigger.ServerID() != w.ServerID || !w.Trigger.Matches(row.Manifest) {
		return plugins.Installation{}, plugins.ErrConflict
	}

	return installation(row), nil
}

func checkPluginCapability(tx *gorm.DB, w plugins.Work, permission string) error {
	var target database.Plugin

	err := authorizedPlugin(tx, w).Select("plugins.manifest").Limit(1).Find(&target).Error
	if err != nil {
		return err
	}

	if !target.Manifest.Allows(permission) {
		return plugins.ErrConflict
	}

	return nil
}

// BeforeSend commits the recovery fence before starting the external request.
func (r *PluginRepository) BeforeSend(ctx context.Context, w plugins.Work) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return markPluginWrite(tx, w, plugins.PermissionHTTP)
	})
}

// Recheck authority on every write, even after a previous one set the marker.
func markPluginWrite(tx *gorm.DB, w plugins.Work, permission string) error {
	if err := checkPluginCapability(tx, w, permission); err != nil {
		return err
	}

	now := time.Now().Unix()

	result := pluginLease(tx, w, now).Updates(map[string]any{"state": plugins.RunSending, "updated_at": now})
	if result.Error == nil && result.RowsAffected != 1 {
		return plugins.ErrConflict
	}

	return result.Error
}

func retryablePluginFailure(state plugins.RunState, message string) bool {
	return state == plugins.RunFailed && message != plugins.RequestFailed
}

func updatePluginRun(tx *gorm.DB, row *database.PluginRun, state plugins.RunState, message string, now, next int64) error {
	changes := map[string]any{"state": state, "error": message, "next_attempt_at": next, "lease": "", "updated_at": now}
	if row.NoticeOutcome != "" {
		changes["notice_outcome"] = row.NoticeOutcome
	}

	if row.ServerAction != "" {
		changes["server_action"] = row.ServerAction
		changes["server_action_outcome"] = row.ServerActionOutcome
		changes["operation_id"] = row.OperationID
	}

	if state != plugins.RunPending && !retryablePluginFailure(state, message) {
		changes["payload"] = nil
	}

	return tx.Model(&database.PluginRun{}).Where("id = ?", row.ID).Updates(changes).Error
}

// PluginResult keeps staged effects private until the invocation succeeds.
type PluginResult struct {
	State        plugins.RunState
	Message      string
	Retry        bool
	Notice       *plugins.Notice
	ServerAction model.ServerAction
}

// Finish publishes staged effects and settles the lease in one transaction.
// Retry is reserved for known failures, including definitive provider rejection.
func (r *PluginRepository) Finish(ctx context.Context, w plugins.Work, result PluginResult) (bool, error) {
	state, message := result.State, result.Message
	if state != plugins.RunDelivered && state != plugins.RunFailed && state != plugins.RunCancelled {
		return false, plugins.ErrInvalid
	}

	var suspended bool

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		now := time.Now().Unix()

		var row database.PluginRun
		if err := pluginLease(tx, w, now).Select("id", "plugin_id", "state", "attempts", "schedule_run_id", "action_user_id", "delegated").Limit(1).Find(&row).Error; err != nil {
			return err
		}

		if row.State == "" {
			return plugins.ErrConflict
		}

		if state == plugins.RunDelivered && result.Notice != nil {
			outcome, err := publishPluginNotice(tx, w, *result.Notice, now)
			if errors.Is(err, plugins.ErrConflict) {
				// Authority (e.g. the initiating user's server grant) can
				// lapse without revoking the lease. Do not replay this run.
				state, message = plugins.RunCancelled, ""
			} else if err != nil {
				return err
			}

			row.NoticeOutcome = outcome
		}

		if state == plugins.RunDelivered && result.ServerAction != "" {
			if err := queuePluginOperation(tx, w, result.ServerAction, &row, now); err != nil {
				return err
			}
		}

		if state == plugins.RunCancelled && row.State == plugins.RunSending {
			state, message = plugins.RunFailed, plugins.RequestFailed
		}

		if result.Retry && retryablePluginFailure(state, message) && row.Attempts < pluginMaxAttempts {
			delay := [...]int64{5, 30}[row.Attempts-1]
			return updatePluginRun(tx, &row, plugins.RunPending, message, now, now+delay)
		}

		var err error

		suspended, err = finishPluginRun(tx, &row, state, message, now)

		return err
	})

	return suspended && err == nil, err
}

// Recovery and live workers must commit the terminal result, failure streak
// and any resulting suspension together. A retry is not a terminal result.
func finishPluginRun(tx *gorm.DB, row *database.PluginRun, state plugins.RunState, message string, now int64) (bool, error) {
	if err := updatePluginRun(tx, row, state, message, now, 0); err != nil {
		return false, err
	}

	// A delegate cannot suspend the installation for other servers or
	// reset the failure streak of automated work. Keep the run in activity.
	if row.Delegated {
		return false, nil
	}

	if err := finishPluginExecution(tx, row.ScheduleRunID, state, message, now); err != nil || state == plugins.RunCancelled {
		return false, err
	}

	var item database.Plugin
	if err := tx.Select("failures").Where("id = ? AND state = ?", row.PluginID, plugins.Enabled).Take(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, plugins.ErrConflict
		}

		return false, err
	}

	if state == plugins.RunDelivered {
		item.Failures, message = 0, ""
	} else {
		item.Failures++
	}

	changes := map[string]any{"failures": item.Failures, "error": message, "updated_at": now}

	suspended := item.Failures >= 5
	if suspended {
		changes["state"], changes["generation"] = plugins.Faulted, rand.Text()
	}

	if err := tx.Model(&database.Plugin{}).Where("id = ?", row.PluginID).Updates(changes).Error; err != nil || !suspended {
		return false, err
	}

	if _, err := revokePlugin(tx, row.PluginID, now, false); err != nil {
		return false, err
	}

	_, err := NewEventPublisher(tx, false).Publish(tx.Statement.Context, events.PluginSuspended{PluginID: row.PluginID}, time.Unix(now, 0))

	return true, err
}

// Retry requeues a safe failure after checking current grants and capacity.
func (r *PluginRepository) Retry(ctx context.Context, id string, run int64, revision string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var row database.PluginRun
		if err := tx.Where("plugin_id = ? AND id = ?", id, run).Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return plugins.ErrNotFound
			}

			return err
		}

		if revision == "" || row.Revision != revision {
			return plugins.ErrRevision
		}

		if !retryablePluginFailure(row.State, row.Error) {
			return plugins.ErrConflict
		}

		_, generation, err := recoverPluginTrigger(tx, row)
		if err != nil {
			return err
		}

		active, err := activePluginRuns(tx, id)
		if err != nil {
			return err
		}

		if pluginQueueAtCapacity(active, directPluginAction(&row)) {
			return plugins.ErrQueueFull
		}

		now := time.Now().Unix()

		return tx.Model(&row).Updates(map[string]any{
			"state": plugins.RunPending, "generation": generation, "error": "", "attempts": 0, "next_attempt_at": now, "updated_at": now,
		}).Error
	})
}
