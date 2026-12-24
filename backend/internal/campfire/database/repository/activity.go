package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/recurrence"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrScheduleChanged rejects a mutation based on a superseded definition.
var ErrScheduleChanged = errors.New("schedule changed; review the current schedule before trying again")

// ScheduleActor binds an interactive request to the reviewed configuration.
// Automatic occurrences use the saved owner and scopes instead.
type ScheduleActor struct {
	UserID   int64
	Revision int64
	Scopes   []model.PermissionID
}

// ActivityRepository persists recurring schedules, executions and audit metadata.
type ActivityRepository struct {
	db        *gorm.DB
	publisher *EventPublisher
}

// NewActivityRepository constructs activity storage on the panel database.
func NewActivityRepository(db *gorm.DB, publishers ...*EventPublisher) *ActivityRepository {
	return &ActivityRepository{db: db, publisher: eventPublisher(db, publishers)}
}

const scheduleColumns = "schedules.*, COALESCE(users.username, '') AS username"

func scheduleUsers(tx *gorm.DB) *gorm.DB {
	return tx.Model(&database.Schedule{}).Select(scheduleColumns).Joins("LEFT JOIN users ON users.id = schedules.run_as_user_id")
}

// Manual support belongs to the pinned package. Availability depends on the
// current installation and grant, independently of whether the schedule is paused.
func scheduleViews(tx *gorm.DB) *gorm.DB {
	available := pluginGrants(tx).Select("1").
		Where("plugins.id = schedules.plugin_id AND plugins.digest = schedules.plugin_digest AND g.server_id = schedules.server_id")

	return scheduleUsers(tx).Select(scheduleColumns+", CASE WHEN schedules.action = ? THEN NOT EXISTS (?) ELSE false END AS plugin_unavailable", database.ScheduleActionPlugin, available)
}

// ReadSchedules binds grant resolution, counts and rows to one read snapshot.
func (r *ActivityRepository) ReadSchedules(ctx context.Context, read func(*AccessRepository, *ActivityRepository) error) error {
	return database.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return read(NewAccessRepository(tx), NewActivityRepository(tx))
	})
}

// ScheduleAccess bounds both definitions and execution history. An empty
// allowlist denies access; AllServers also permits retained execution history.
type ScheduleAccess struct {
	AllServers     bool
	IncludePlugins bool
	ServerIDs      []string
}

func (access ScheduleAccess) apply(query *gorm.DB) *gorm.DB {
	if !access.IncludePlugins {
		query = query.Where("action <> ?", database.ScheduleActionPlugin)
	}

	if !access.AllServers {
		query = query.Where("server_id IN ?", access.ServerIDs)
	}

	return query
}

// Schedules lists only servers currently visible to the caller.
func (r *ActivityRepository) Schedules(ctx context.Context, access ScheduleAccess, serverID string) ([]database.Schedule, error) {
	items := []database.Schedule{}

	query := access.apply(scheduleViews(r.db.WithContext(ctx))).Order("schedules.created_at DESC, schedules.id DESC")
	if serverID != "" {
		query = query.Where("server_id = ?", serverID)
	}

	err := query.Find(&items).Error
	for i := range items {
		items[i].Command = ""
	}

	return items, err
}

// Schedule loads a definition privately, including its command for execution.
func (r *ActivityRepository) Schedule(ctx context.Context, id string) (database.Schedule, error) {
	var item database.Schedule

	err := scheduleUsers(r.db.WithContext(ctx)).Take(&item, "schedules.id = ?", id).Error

	return item, accessError(err)
}

// SaveSchedule replaces a definition; editing explicitly assumes execution ownership.
func (r *ActivityRepository) SaveSchedule(ctx context.Context, item *database.Schedule, create bool) error {
	db := r.db.WithContext(ctx)
	if item.Action != database.ScheduleActionPlugin {
		return saveSchedule(db, item, create)
	}

	return database.Transaction(db, func(tx *gorm.DB) error {
		if _, err := scheduledPlugin(tx, item, item.RunAsUserID); err != nil {
			return err
		}

		return saveSchedule(tx, item, create)
	})
}

func saveSchedule(db *gorm.DB, item *database.Schedule, create bool) error {
	if create {
		item.Revision = 1

		query := db.Omit("Server")
		if item.InitialBackup {
			result := query.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "initial_server_id"}}, DoNothing: true}).Create(item)
			if result.Error != nil {
				return accessError(result.Error)
			}

			if result.RowsAffected == 0 {
				var stored database.Schedule
				if err := scheduleUsers(db).Take(&stored, "initial_server_id = ?", item.ServerID).Error; err != nil {
					return err
				}

				// A lost create receipt may recover the original draft, never
				// adopt a newer revision for an unreviewed update or deletion.
				if stored.Revision != item.Revision || stored.ServerID != item.ServerID || stored.Name != item.Name ||
					stored.Action != item.Action || stored.RunAsUserID != item.RunAsUserID ||
					!slices.Equal(stored.AuthorizationScopes, item.AuthorizationScopes) ||
					stored.CronExpression != item.CronExpression || stored.TimeZone != item.TimeZone ||
					stored.CronExpression == "" && stored.NextRunAt != item.NextRunAt ||
					stored.BackupMode != item.BackupMode || stored.BackupStopServer != item.BackupStopServer ||
					stored.Enabled != item.Enabled || stored.OnlyWhenRunning != item.OnlyWhenRunning {
					return ErrScheduleChanged
				}

				*item = stored
			}

			return nil
		}

		return accessError(query.Create(item).Error)
	}

	// Compare and replace in the same statement, including for Spark actions.
	query := db.Model(&database.Schedule{}).Where("id = ? AND server_id = ? AND revision = ?", item.ID, item.ServerID, item.Revision).
		Where("(action = ?) = ?", database.ScheduleActionPlugin, item.Action == database.ScheduleActionPlugin)

	item.Revision++

	result := query.Select("Revision", "Name", "Action", "Command", "BackupMode", "BackupStopServer", "PluginID", "PluginAction", "PluginDigest", "PluginManual",
		"CronExpression", "TimeZone", "OnlyWhenRunning", "NextRunAt", "Enabled", "RunAsUserID", "AuthorizationScopes").Updates(item)
	if result.Error != nil || result.RowsAffected == 0 {
		item.Revision--

		if result.Error != nil {
			return result.Error
		}

		return ErrScheduleChanged
	}

	return nil
}

// SetScheduleEnabled changes only scheduling state and execution ownership.
func (r *ActivityRepository) SetScheduleEnabled(ctx context.Context, id string, enabled bool, actor ScheduleActor) (database.Schedule, error) {
	var item database.Schedule

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := scheduleViews(tx).Take(&item, "schedules.id = ?", id).Error; err != nil {
			return accessError(err)
		}

		if item.Revision != actor.Revision {
			return ErrScheduleChanged
		}

		if item.Enabled == enabled {
			return nil
		}

		if enabled {
			if item.Action == database.ScheduleActionPlugin {
				if _, err := scheduledPlugin(tx, &item, actor.UserID); err != nil {
					return err
				}
			}

			if item.CronExpression == "" {
				if item.NextRunAt <= time.Now().Unix() {
					return ErrAccessInput
				}
			} else {
				next, err := recurrence.Next(item.CronExpression, item.TimeZone, time.Now(), 1)
				if err != nil {
					return ErrAccessInput
				}

				item.NextRunAt = next[0]
			}
		}

		item.Enabled, item.RunAsUserID, item.AuthorizationScopes = enabled, actor.UserID, actor.Scopes

		item.Revision++
		if err := tx.Model(&item).Select("Revision", "Enabled", "NextRunAt", "RunAsUserID", "AuthorizationScopes").Updates(&item).Error; err != nil {
			return err
		}

		return scheduleViews(tx).Take(&item, "schedules.id = ?", id).Error
	})

	return item, err
}

// System pauses invalidate open forms only when the enabled state changes.
func pauseSchedules(query *gorm.DB) error {
	return query.Model(&database.Schedule{}).Where("enabled = true").Updates(map[string]any{
		"enabled": false, "revision": gorm.Expr("revision + 1"),
	}).Error
}

// DeleteSchedule removes a reviewed definition, preserving all execution records.
func (r *ActivityRepository) DeleteSchedule(ctx context.Context, id string, revision int64) error {
	result := r.db.WithContext(ctx).Delete(&database.Schedule{}, "id = ? AND revision = ?", id, revision)
	if result.Error == nil && result.RowsAffected == 0 {
		return ErrScheduleChanged
	}

	return result.Error
}

func activeScheduleRuns(db *gorm.DB) *gorm.DB {
	return db.Model(&database.ScheduleRun{}).Where("state IN ?", []execution.State{execution.Dispatching, execution.Running})
}

// Due lists definitions eligible to start; it never creates execution records.
func (r *ActivityRepository) Due(ctx context.Context, now time.Time) ([]database.Schedule, error) {
	return r.DueAfter(ctx, now, nil)
}

// DueAfter pages by due time and identity without consuming pending occurrences.
func (r *ActivityRepository) DueAfter(ctx context.Context, now time.Time, after *database.Schedule) ([]database.Schedule, error) {
	items := []database.Schedule{}

	db := r.db.WithContext(ctx)
	active := activeScheduleRuns(db).Select("1").Where("schedule_runs.schedule_id = schedules.id")

	query := scheduleUsers(db).Where("schedules.enabled = true AND next_run_at <= ?", now.Unix()).
		Where("NOT EXISTS (?)", active)
	if after != nil {
		query = query.Where("next_run_at > ? OR (next_run_at = ? AND schedules.id > ?)", after.NextRunAt, after.NextRunAt, after.ID)
	}

	err := query.Order("next_run_at, schedules.id").Limit(100).Find(&items).Error

	return items, err
}

// ClaimSchedule snapshots the current definition and atomically consumes its due occurrence.
// A non-nil actor requests an immediate attempt, including for a paused schedule.
func (r *ActivityRepository) ClaimSchedule(ctx context.Context, id string, now time.Time, actor *ScheduleActor) (database.ScheduleRun, error) {
	var run database.ScheduleRun

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var item database.Schedule
		if err := scheduleUsers(tx).Take(&item, "schedules.id = ?", id).Error; err != nil {
			return err
		}

		if actor != nil && actor.Revision != item.Revision {
			return ErrScheduleChanged
		}

		if actor == nil && (!item.Enabled || item.NextRunAt > now.Unix()) {
			return ErrAccessConflict
		}

		var active int64
		if err := activeScheduleRuns(tx).Where("schedule_id = ?", id).Count(&active).Error; err != nil {
			return err
		}

		if active != 0 {
			return ErrAccessConflict
		}

		userID, username := item.RunAsUserID, item.Username

		if actor != nil {
			var user database.User
			if err := tx.Where("disabled = false").Take(&user, actor.UserID).Error; err != nil {
				return err
			}

			userID, username = user.ID, user.Username
		}

		var server database.Server
		if err := tx.Take(&server, "id = ?", item.ServerID).Error; err != nil {
			return err
		}

		run = database.ScheduleRun{ID: rand.Text(), ScheduleID: item.ID, OnlyWhenRunning: item.OnlyWhenRunning, Recurring: actor == nil && item.CronExpression != "", ServerID: item.ServerID, ServerName: server.Name, UserID: userID, Username: username, Action: item.Action, Content: item.Command, State: execution.Dispatching, CreatedAt: now.Unix(), StartedAt: now.Unix()}
		run.AuthorizationScopes = item.AuthorizationScopes

		if item.Action == model.ServerActionBackup {
			run.BackupMode = item.BackupMode.Normalized()

			run.BackupStopServer = item.BackupStopServer
		}

		run.AuthorizationPermission = accessperm.ServerSchedulesManage
		if actor != nil {
			run.AuthorizationPermission = accessperm.ServerSchedulesRun
			run.AuthorizationScopes = actor.Scopes
		}

		if item.CronExpression == "" {
			if err := pauseSchedules(tx.Where("id = ?", item.ID)); err != nil {
				return err
			}
		} else if actor == nil || item.NextRunAt <= now.Unix() {
			next, err := recurrence.Next(item.CronExpression, item.TimeZone, now, 1)
			if err != nil {
				return err
			}

			if err := tx.Model(&item).Update("next_run_at", next[0]).Error; err != nil {
				return err
			}
		}

		if item.Action == database.ScheduleActionPlugin {
			return claimPluginSchedule(tx, &item, &run, actor != nil, now)
		}

		return tx.Create(&run).Error
	})

	return run, accessError(err)
}

// CreateRun persists an execution before any node command is issued.
func (r *ActivityRepository) CreateRun(ctx context.Context, run *database.ScheduleRun) error {
	return r.db.WithContext(ctx).Create(run).Error
}

// Run loads one retained execution privately.
func (r *ActivityRepository) Run(ctx context.Context, id string) (database.ScheduleRun, error) {
	var run database.ScheduleRun

	err := r.db.WithContext(ctx).Take(&run, "id = ?", id).Error

	return run, accessError(err)
}

// Runs returns paginated execution history with current server visibility enforced.
func (r *ActivityRepository) Runs(ctx context.Context, userID int64, admin bool, serverID, before string) ([]database.ScheduleRun, error) {
	return r.runs(ctx, userID, admin, serverID, before, "", false)
}

// ScheduleRuns excludes direct operations while retaining runs of deleted schedules.
func (r *ActivityRepository) ScheduleRuns(ctx context.Context, userID int64, admin bool, serverID, before, scheduleID string) ([]database.ScheduleRun, error) {
	return r.runs(ctx, userID, admin, serverID, before, scheduleID, true)
}

func (r *ActivityRepository) runs(ctx context.Context, userID int64, admin bool, serverID, before, scheduleID string, schedulesOnly bool) ([]database.ScheduleRun, error) {
	items := []database.ScheduleRun{}

	query := r.db.WithContext(ctx).Omit("Content").Order("created_at DESC, id DESC")
	if schedulesOnly {
		query = query.Where("schedule_id <> ''")
	}

	if !admin {
		query = query.Where("action <> ? AND server_id IN (?)", database.ScheduleActionPlugin, visibleServers(r.db.WithContext(ctx), userID))
	}

	if serverID != "" {
		query = query.Where("server_id = ?", serverID)
	}

	if scheduleID != "" {
		query = query.Where("schedule_id = ?", scheduleID)
	}

	query, err := historyBefore(query, &database.ScheduleRun{}, before)
	if err != nil {
		return nil, err
	}

	err = query.Limit(100).Find(&items).Error

	return items, err
}

// ExecutionRow distinguishes retained history from live server operations.
type ExecutionRow struct {
	database.ScheduleRun
	ServerExists bool `json:"-"`
}

func executionRows(db *gorm.DB, checkServerExists bool) *gorm.DB {
	// Project public fields and the trigger discriminator, never the command,
	// authorization scopes or plugin operation token.
	const columns = `id, schedule_id, recurring, retry_of, server_id, server_name, user_id, username,
		action, plugin_id, plugin_action, plugin_digest, backup_stop_server, backup_mode, authorization_permission,
		state, message, created_at, started_at, finished_at`

	// An allowlist of live servers in the same snapshot needs no lookup.
	exists := "TRUE"

	if checkServerExists {
		exists = "EXISTS (SELECT 1 FROM servers WHERE servers.id = schedule_runs.server_id)"
	}

	return db.Model(&database.ScheduleRun{}).Select(columns + ", " + exists + " AS server_exists")
}

// ExecutionPage applies execution access before counting or selecting a page.
// Unrestricted readers can see retained history after its server is deleted.
func (r *ActivityRepository) ExecutionPage(ctx context.Context, access ScheduleAccess, serverID, scheduleID string, request pagination.Request) (pagination.Page[ExecutionRow], error) {
	query := executionRows(r.db.WithContext(ctx), access.AllServers).Where("schedule_id <> ''")
	query = access.apply(query)

	if serverID != "" {
		query = query.Where("server_id = ?", serverID)
	}

	if scheduleID != "" {
		query = query.Where("schedule_id = ?", scheduleID)
	}

	return pagination.Read[ExecutionRow](query.Order("created_at DESC, id DESC"), request)
}

// AuditPage counts and pages filtered administrator audit metadata.
func (r *ActivityRepository) AuditPage(ctx context.Context, action, target string, request pagination.Request) (pagination.Page[database.AuditEvent], error) {
	query := r.db.WithContext(ctx).Model(&database.AuditEvent{}).Preload("User", func(tx *gorm.DB) *gorm.DB { return tx.Unscoped() }).Preload("User.Role")
	if action != "" {
		query = query.Where("action = ?", action)
	}

	if target != "" {
		query = query.Where("target = ?", target)
	}

	return pagination.Read[database.AuditEvent](query.Order("created_at DESC, id DESC"), request)
}

// Pending returns a bounded batch for the single panel worker.
func (r *ActivityRepository) Pending(ctx context.Context) ([]database.ScheduleRun, error) {
	items := []database.ScheduleRun{}
	err := r.db.WithContext(ctx).Where("action <> ?", database.ScheduleActionPlugin).
		Where("state = ? OR (state = ? AND plugin_id <> '')", execution.Running, execution.Queued).
		Order("polled_at, created_at, id").Limit(100).Find(&items).Error

	return items, err
}

// TouchRun rotates pending work fairly across the bounded worker pool.
func (r *ActivityRepository) TouchRun(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Model(&database.ScheduleRun{}).Where("id = ?", id).Update("polled_at", time.Now().UnixNano()).Error
}

// UpdateRun transitions an execution without allowing a terminal result to be overwritten.
func (r *ActivityRepository) UpdateRun(ctx context.Context, id string, state execution.State, message string, now time.Time) error {
	updates := map[string]any{"state": state, "message": message}
	switch state {
	case execution.Running, execution.Dispatching:
		updates["started_at"] = now.Unix()
	default:
		updates["finished_at"] = now.Unix()
		updates["content"] = ""
	}

	return r.db.WithContext(ctx).Model(&database.ScheduleRun{}).Where("id = ? AND state IN ?", id, []execution.State{execution.Dispatching, execution.Running}).Updates(updates).Error
}

// FinishRun atomically retains a terminal result and its audit record exactly once.
func (r *ActivityRepository) FinishRun(ctx context.Context, run database.ScheduleRun, state execution.State, message string, now time.Time) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return finishExecution(tx, r.publisher.inTransaction(tx), run, state, message, now)
	})
}

func finishExecution(tx *gorm.DB, publisher *EventPublisher, run database.ScheduleRun, state execution.State, message string, now time.Time) error {
	result := tx.Model(&database.ScheduleRun{}).Where("id = ? AND state IN ?", run.ID, []execution.State{execution.Dispatching, execution.Running}).Updates(map[string]any{"state": state, "message": message, "finished_at": now.Unix(), "content": ""})
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}

	_, err := publisher.Publish(tx.Statement.Context, events.OperationFinished{
		ServerID: run.ServerID, OperationID: run.ID, UserID: run.UserID, Username: run.Username,
		Action: run.Action, State: state, BackupMode: run.BackupMode, PluginID: run.PluginID,
	}, now)

	return err
}

// Recover marks uncertain in-flight operations explicitly instead of replaying mutations.
func (r *ActivityRepository) Recover(ctx context.Context, now time.Time) error {
	var runs []database.ScheduleRun
	// The plugin outbox owns lease recovery for panel-local actions.
	if err := r.db.WithContext(ctx).Where("state IN ? AND action <> ?", []execution.State{execution.Running, execution.Dispatching}, database.ScheduleActionPlugin).Find(&runs).Error; err != nil {
		return err
	}

	for _, run := range runs {
		if err := r.FinishRun(ctx, run, execution.Interrupted, "Panel restarted; verify server state before retrying.", now); err != nil {
			return err
		}
	}

	var requests []database.AuditEvent

	return r.db.WithContext(ctx).Where("outcome = ?", audit.Pending).FindInBatches(&requests, 100, func(_ *gorm.DB, _ int) error {
		for _, request := range requests {
			request.Outcome = audit.Interrupted
			if err := r.FinishAudit(ctx, request); err != nil {
				return err
			}
		}

		return nil
	}).Error
}

// BeginAudit durably records intent before an authenticated mutation.
func (r *ActivityRepository) BeginAudit(ctx context.Context, event *database.AuditEvent) error {
	_, err := r.publisher.Publish(ctx, requestEvent(*event), time.Unix(event.CreatedAt, 0))
	return err
}

// FinishAudit records only allowlisted action, target, actor and outcome metadata.
func (r *ActivityRepository) FinishAudit(ctx context.Context, event database.AuditEvent) error {
	_, err := r.publisher.Publish(ctx, events.RequestFinished{RequestStarted: requestEvent(event)}, time.Unix(event.CreatedAt, 0))
	return err
}

// Audit lists administrator-only metadata with bounded pagination and optional filters.
func (r *ActivityRepository) Audit(ctx context.Context, before, action, target string) ([]database.AuditEvent, error) {
	items := []database.AuditEvent{}

	query := r.db.WithContext(ctx).Preload("User", func(tx *gorm.DB) *gorm.DB { return tx.Unscoped() }).Preload("User.Role").Order("created_at DESC, id DESC")

	query, err := historyBefore(query, &database.AuditEvent{}, before)
	if err != nil {
		return nil, err
	}

	if action != "" {
		query = query.Where("action = ?", action)
	}

	if target != "" {
		query = query.Where("target = ?", target)
	}

	err = query.Limit(100).Find(&items).Error

	return items, err
}
