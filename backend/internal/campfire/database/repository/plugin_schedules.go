package repository

import (
	"errors"
	"slices"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const pluginDeliveryUncertain = "plugin.delivery_uncertain"

// An edit can approve a different package. Enabling or dispatching an existing
// definition cannot silently switch to a new implementation of the same ID.
func scheduledPlugin(tx *gorm.DB, item *database.Schedule, userID int64) (pluginTarget, error) {
	if item.AuthorizationScopes != nil {
		return pluginTarget{}, plugins.ErrConflict
	}

	target, err := actionTarget(tx, item.PluginID, item.ServerID, userID)
	if err != nil {
		return pluginTarget{}, err
	}

	if item.PluginDigest != target.Digest || !target.Manifest.AllowsAction(item.PluginAction, plugins.ActionSchedule) {
		return pluginTarget{}, plugins.ErrConflict
	}

	item.PluginManual = target.Manifest.AllowsAction(item.PluginAction, plugins.ActionManual)

	return target, nil
}

// The schedule occurrence, execution and outbox entry commit together. Never
// replay missed intervals or report success merely because the queue accepted it.
func claimPluginSchedule(tx *gorm.DB, item *database.Schedule, run *database.ScheduleRun, manual bool, now time.Time) error {
	run.PluginID, run.PluginAction, run.PluginDigest = item.PluginID, item.PluginAction, item.PluginDigest
	run.State = execution.Running

	target, err := scheduledPlugin(tx, item, run.UserID)
	if err == nil {
		trigger := plugins.ActionTrigger{ActionID: item.PluginAction, Server: item.ServerID, RunID: run.ID, ScheduleID: item.ID, Mode: plugins.ActionSchedule}
		if manual {
			trigger.Mode = plugins.ActionManual
		}

		err = enqueueAction(tx, &target, &trigger, run.UserID, now.Unix())
	}

	if err == nil {
		return tx.Create(run).Error
	}

	// Interactive failures roll back the claim. Automatic runs consume the
	// occurrence on a full queue, but pause if authorization has been lost.
	if manual {
		return err
	}

	var message string

	switch {
	case errors.Is(err, plugins.ErrQueueFull):
		message = "plugin.queue_full"
	case errors.Is(err, plugins.ErrConflict):
		message = "plugin.schedule_unavailable"

		if err := pauseSchedules(tx.Where("id = ?", item.ID)); err != nil {
			return err
		}
	default:
		return err
	}

	if err := tx.Create(run).Error; err != nil {
		return err
	}

	run.State, run.Message, run.FinishedAt = execution.Skipped, message, now.Unix()

	return finishExecution(tx, NewEventPublisher(tx, false), *run, run.State, run.Message, now)
}

func finishPluginExecution(tx *gorm.DB, id string, result plugins.RunState, message string, now int64) error {
	if id == "" {
		return nil
	}

	return finishPluginExecutions(tx, []string{id}, result, message, now)
}

// Only the first terminal outcome closes the scheduler's execution. Operator
// retries may still have a link, so publish only the rows actually transitioned.
func finishPluginExecutions(tx *gorm.DB, ids []string, result plugins.RunState, message string, now int64) error {
	var state execution.State

	switch result {
	case plugins.RunDelivered:
		state, message = execution.Succeeded, ""
	case plugins.RunUncertain:
		state, message = execution.Interrupted, pluginDeliveryUncertain
	case plugins.RunCancelled:
		state, message = execution.Cancelled, "plugin.schedule_cancelled"
	case plugins.RunFailed:
		state = execution.Failed
	default:
		return plugins.ErrInvalid
	}

	// A server revocation can span multiple full plugin queues.
	for batch := range slices.Chunk(ids, pluginQueueLimit) {
		var finished []events.OperationFinished

		err := tx.Table("schedule_runs").Model(&finished).
			Where("id IN ? AND action = ? AND state = ?", batch, database.ScheduleActionPlugin, execution.Running).
			Clauses(clause.Returning{Columns: []clause.Column{
				{Name: "id", Alias: "operation_id"}, {Name: "server_id"}, {Name: "user_id"}, {Name: "username"},
				{Name: "action"}, {Name: "state"}, {Name: "backup_mode"},
			}}).Updates(map[string]any{"state": state, "message": message, "finished_at": now, "content": ""}).Error
		if err != nil {
			return err
		}

		if err := NewEventPublisher(tx, false).publishPluginExecutions(finished, now); err != nil {
			return err
		}
	}

	return nil
}
