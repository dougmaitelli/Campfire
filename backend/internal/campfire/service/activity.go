package service

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/recurrence"
	"campfire/internal/shared/model"
)

type actorKey struct{}

var errSparkDisabled = errors.New("spark is disabled before dispatch")
var errServerNotRunning = errors.New("schedule requires a running server")

// WithActor binds authenticated identity to service mutations and their execution records.
func WithActor(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, actorKey{}, principal)
}

const activityWorkers = 4

// ActivityService coordinates recurring work, retained execution history and audits.
type ActivityService struct {
	Store     *repository.ActivityRepository
	Retention HistoryRetention
	lifecycle *ServerLifecycleService
	auth      *AuthService
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	mu        sync.Mutex
	active    map[string]bool
	checking  map[string]bool
}

// NewActivityService constructs the single-panel scheduler without starting background work.
func NewActivityService(store *repository.ActivityRepository, lifecycle *ServerLifecycleService, auth *AuthService) *ActivityService {
	return &ActivityService{
		Store: store, lifecycle: lifecycle, auth: auth,
		active: make(map[string]bool), checking: make(map[string]bool),
	}
}

func (s *ActivityService) readSchedules(ctx context.Context, principal Principal, serverID string, read func(*repository.ActivityRepository, ScheduleReadScope) error) error {
	return s.Store.ReadSchedules(ctx, func(grants *repository.AccessRepository, store *repository.ActivityRepository) error {
		access := AccessService{store: grants}

		scope, err := access.ScheduleAccess(ctx, principal, serverID)
		if err != nil {
			return err
		}

		return read(store, scope)
	})
}

// Schedules lists definitions visible to the current credential.
func (s *ActivityService) Schedules(ctx context.Context, principal Principal, serverID string) ([]database.Schedule, error) {
	var items []database.Schedule

	err := s.readSchedules(ctx, principal, serverID, func(store *repository.ActivityRepository, scope ScheduleReadScope) error {
		var err error

		items, err = store.Schedules(ctx, scope.ScheduleAccess, serverID)

		return err
	})

	return items, err
}

// ExecutionHistoryItem adds a caller-specific decision to history, not run receipts.
type ExecutionHistoryItem struct {
	database.ScheduleRun
	CanRetryOperation bool `json:"can_retry_operation"`
}

// ExecutionPage applies the same credential scope before paging retained history.
func (s *ActivityService) ExecutionPage(ctx context.Context, principal Principal, serverID, scheduleID string, request pagination.Request) (pagination.Page[ExecutionHistoryItem], error) {
	var page pagination.Page[ExecutionHistoryItem]

	err := s.readSchedules(ctx, principal, serverID, func(store *repository.ActivityRepository, scope ScheduleReadScope) error {
		rows, err := store.ExecutionPage(ctx, scope.ScheduleAccess, serverID, scheduleID, request)
		if err != nil {
			return err
		}

		page.Pagination = rows.Pagination
		page.Items = make([]ExecutionHistoryItem, len(rows.Items))

		for i, row := range rows.Items {
			grants := scope.serverGrants[row.ServerID]

			if scope.AllServers {
				grants = scope.adminGrants
			}

			page.Items[i] = ExecutionHistoryItem{
				ScheduleRun:       row.ScheduleRun,
				CanRetryOperation: CanRetryOperation(row, grants),
			}
		}

		return nil
	})

	return page, err
}

// Start recovers interrupted records and starts bounded background processing.
func (s *ActivityService) Start(ctx context.Context) error {
	if err := s.Retention.Validate(); err != nil {
		return err
	}

	if err := s.Store.Recover(ctx, time.Now()); err != nil {
		return err
	}

	ctx, s.cancel = context.WithCancel(ctx)
	// Admission and replay receipts expire even when all history is retained.
	s.wg.Add(2)
	go s.maintainHistory(ctx)
	go func() {
		defer s.wg.Done()

		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()

		var after *database.Schedule

		for {
			runs, err := s.Store.Pending(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("read active executions", "error", err)
			}

			for _, run := range runs {
				s.dispatchPending(ctx, run)
			}

			schedules, err := s.Store.DueAfter(ctx, time.Now(), after)
			if err != nil && ctx.Err() == nil {
				slog.Error("read due schedules", "error", err)
			}

			// Advance even when this page is unavailable or busy. Wrap after the
			// final page so skipped occurrences are retried without changing them.
			if err == nil {
				after = nil
				if len(schedules) > 0 {
					after = &schedules[len(schedules)-1]
				}
			}

			for _, item := range schedules {
				s.dispatchDue(ctx, item)
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	return nil
}

func (s *ActivityService) dispatchPending(ctx context.Context, run database.ScheduleRun) {
	if s.reserve(run.ServerID, run.State == execution.Queued) {
		s.run(ctx, run)
	}
}

func (s *ActivityService) dispatchDue(ctx context.Context, item database.Schedule) {
	// Plugin claims enqueue work transactionally. They neither need a Spark
	// nor occupy a dispatch slot while the panel worker owns the attempt.
	plugin := item.Action == database.ScheduleActionPlugin
	if !plugin && (!s.available(ctx, item.ServerID) || !s.reserve(item.ServerID, false)) {
		return
	}

	run, err := s.Store.ClaimSchedule(ctx, item.ID, time.Now(), nil)
	if err != nil {
		if !plugin {
			s.release(item.ServerID)
		}

		if !errors.Is(err, repository.ErrAccessConflict) && !errors.Is(err, repository.ErrAccessNotFound) && ctx.Err() == nil {
			slog.Error("claim scheduled execution", "error", err)
		}

		return
	}

	if !plugin {
		s.run(ctx, run)
	}
}

// available leaves definitions pending while the assigned Spark cannot accept work.
func (s *ActivityService) available(ctx context.Context, serverID string) bool {
	server, err := s.lifecycle.Servers.Get(ctx, serverID)
	if err != nil {
		return false
	}

	node, err := s.lifecycle.Sparks.Get(ctx, server.SparkID)

	return err == nil && !node.Disabled && (s.lifecycle.Sparks.connectivity == nil || node.Connected)
}

// Queued plugin work checks authorization, expiry and connectivity in a
// separate bounded pool. Both pools exclude other work on the same server.
func (s *ActivityService) reserve(serverID string, queued bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.active[serverID] || s.checking[serverID] {
		return false
	}

	pool := s.active
	if queued {
		pool = s.checking
	}

	if len(pool) >= activityWorkers {
		return false
	}

	pool[serverID] = true

	return true
}

func (s *ActivityService) promote(serverID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.active) >= activityWorkers {
		return false
	}

	delete(s.checking, serverID)
	s.active[serverID] = true

	return true
}

func (s *ActivityService) release(serverID string) {
	s.mu.Lock()
	delete(s.active, serverID)
	delete(s.checking, serverID)
	s.mu.Unlock()
}

func (s *ActivityService) run(ctx context.Context, run database.ScheduleRun) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.release(run.ServerID)

		if err := s.process(ctx, run); err != nil && ctx.Err() == nil {
			slog.Error("process execution", "run", run.ID, "error", err)
		}
	}()
}

// Close stops polling and waits for bounded dispatch requests, leaving recoverable state.
func (s *ActivityService) Close() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}

func (s *ActivityService) principal(ctx context.Context, userID int64) (Principal, error) {
	user, err := s.auth.store.Access().User(ctx, userID)
	if err != nil {
		return Principal{}, err
	}

	if user.Disabled {
		return Principal{}, repository.ErrAccessDenied
	}

	role, err := s.auth.store.Access().Role(ctx, user.RoleID)
	if err != nil {
		return Principal{}, err
	}

	user.Role = role

	return PrincipalFromSession(database.UserSession{UserID: user.ID, User: user}), nil
}

func (s *ActivityService) authorize(ctx context.Context, principal Principal, serverID string, required model.PermissionID) error {
	permissions, err := s.auth.Access().ServerPermissions(ctx, principal, serverID)
	if err != nil {
		return err
	}

	if !slices.Contains(permissions, accessperm.ServerView) {
		return ErrServerNotFound
	}

	if required == "" || !slices.Contains(permissions, required) {
		return repository.ErrAccessDenied
	}

	return nil
}

// Save validates a recurrence and assigns its execution identity to the editing user.
func (s *ActivityService) Save(ctx context.Context, principal Principal, item database.Schedule, create bool) (database.Schedule, error) {
	if err := s.authorize(ctx, principal, item.ServerID, accessperm.ServerSchedulesManage); err != nil {
		return database.Schedule{}, err
	}

	plugin := item.Action == database.ScheduleActionPlugin
	if plugin && !principal.CanManagePlugins() {
		return database.Schedule{}, repository.ErrAccessDenied
	}

	if item.InitialBackup && (!create || item.Action != model.ServerActionBackup) {
		return database.Schedule{}, repository.ErrAccessInput
	}

	if create {
		item.ID = rand.Text()
		if item.InitialBackup {
			item.InitialServerID = &item.ServerID
		}
	} else {
		old, err := s.Store.Schedule(ctx, item.ID)
		if err != nil {
			return database.Schedule{}, err
		}

		wasPlugin := old.Action == database.ScheduleActionPlugin
		if wasPlugin && !principal.CanManagePlugins() {
			return database.Schedule{}, repository.ErrAccessDenied
		}

		if old.ServerID != item.ServerID || wasPlugin != plugin {
			return database.Schedule{}, repository.ErrAccessInput
		}

		if item.Revision != 0 && item.Revision != old.Revision {
			return database.Schedule{}, repository.ErrScheduleChanged
		}

		item.Revision, item.CreatedAt = old.Revision, old.CreatedAt
		if item.Action == model.ServerActionCommand && old.Action == model.ServerActionCommand && item.Command == "" {
			item.Command = old.Command
		}
	}

	item.Name = strings.TrimSpace(item.Name)
	if item.Name == "" || utf8.RuneCountInString(item.Name) > 100 || strings.ContainsFunc(item.Name, unicode.IsControl) {
		return database.Schedule{}, repository.ErrAccessInput
	}

	item.CronExpression = strings.Join(strings.Fields(item.CronExpression), " ")

	item.TimeZone = strings.TrimSpace(item.TimeZone)
	if item.TimeZone == "" {
		item.TimeZone = "UTC"
	}

	if item.CronExpression == "" {
		if item.NextRunAt <= 0 || item.Enabled && item.NextRunAt <= time.Now().Unix() {
			return database.Schedule{}, repository.ErrAccessInput
		}
	} else {
		next, err := recurrence.Next(item.CronExpression, item.TimeZone, time.Now(), 1)
		if err != nil {
			return database.Schedule{}, repository.ErrAccessInput
		}

		item.NextRunAt = next[0]
	}

	if plugin {
		if item.PluginID == "" || item.PluginAction == "" || item.PluginDigest == "" || item.OnlyWhenRunning ||
			item.Command != "" || item.BackupMode != "" || item.BackupStopServer || item.InitialServerID != nil {
			return database.Schedule{}, repository.ErrAccessInput
		}
	} else if err := s.validateSparkSchedule(ctx, principal, &item); err != nil {
		return database.Schedule{}, err
	}

	if item.Action != model.ServerActionBackup {
		item.BackupMode = model.BackupModeFull
		item.BackupStopServer = false
	}

	item.RunAsUserID, item.Username = principal.UserID, principal.Username
	item.AuthorizationScopes = principal.TokenScopes

	if err := s.Store.SaveSchedule(ctx, &item, create); err != nil {
		return database.Schedule{}, err
	}

	return item, nil
}

func (s *ActivityService) validateSparkSchedule(ctx context.Context, principal Principal, item *database.Schedule) error {
	if item.PluginID != "" || item.PluginAction != "" || item.PluginDigest != "" || item.PluginManual {
		return repository.ErrAccessInput
	}

	if !slices.Contains([]model.ServerAction{model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionBackup, model.ServerActionCommand}, item.Action) {
		return repository.ErrAccessInput
	}

	server, err := s.lifecycle.Servers.Get(ctx, item.ServerID)
	if err != nil {
		return err
	}

	if item.Action == model.ServerActionCommand {
		if !server.ConsoleCommands {
			return errConsoleCommandsUnsupported
		}

		if strings.TrimSpace(item.Command) == "" || len(item.Command) > 4096 || strings.ContainsAny(item.Command, "\r\n\x00") {
			return repository.ErrAccessInput
		}
	} else {
		item.Command = ""
	}

	if item.Action == model.ServerActionBackup {
		item.BackupMode = item.BackupMode.Normalized()
		if _, err := s.lifecycle.backupOptions(ctx, item.ServerID, item.BackupMode); err != nil {
			return err
		}
	}

	return s.authorize(ctx, principal, item.ServerID, accessperm.Action(item.Action))
}

func (s *ActivityService) authorizedSchedule(ctx context.Context, principal Principal, id string, revision int64, required model.PermissionID) (database.Schedule, error) {
	item, err := s.Store.Schedule(ctx, id)
	if err != nil {
		return database.Schedule{}, err
	}

	if err := s.authorize(ctx, principal, item.ServerID, required); err != nil {
		return database.Schedule{}, err
	}

	if item.Action == database.ScheduleActionPlugin {
		if !principal.CanManagePlugins() {
			return database.Schedule{}, repository.ErrAccessDenied
		}
	} else if err := s.authorize(ctx, principal, item.ServerID, accessperm.Action(item.Action)); err != nil {
		return database.Schedule{}, err
	}

	// Even without a client precondition, the repository must only mutate
	// the exact definition whose action and permissions we just checked.
	if revision != 0 && item.Revision != revision {
		return database.Schedule{}, repository.ErrScheduleChanged
	}

	return item, nil
}

// SetEnabled changes a schedule's enabled state with the same authority as editing it.
func (s *ActivityService) SetEnabled(ctx context.Context, principal Principal, id string, revision int64, enabled bool) (database.Schedule, error) {
	item, err := s.authorizedSchedule(ctx, principal, id, revision, accessperm.ServerSchedulesManage)
	if err != nil {
		return database.Schedule{}, err
	}

	if enabled && item.Action == model.ServerActionCommand {
		server, err := s.lifecycle.Servers.Get(ctx, item.ServerID)
		if err != nil {
			return database.Schedule{}, err
		}

		if !server.ConsoleCommands {
			return database.Schedule{}, errConsoleCommandsUnsupported
		}
	}

	return s.Store.SetScheduleEnabled(ctx, id, enabled, repository.ScheduleActor{UserID: principal.UserID, Revision: item.Revision, Scopes: principal.TokenScopes})
}

// Remove stops future recurrences while retaining execution and audit history.
func (s *ActivityService) Remove(ctx context.Context, principal Principal, id string, revision int64) error {
	item, err := s.authorizedSchedule(ctx, principal, id, revision, accessperm.ServerSchedulesManage)
	if err != nil {
		return err
	}

	return s.Store.DeleteSchedule(ctx, id, item.Revision)
}

// RunNow uses the latest authorized definition unless a specific revision is requested.
func (s *ActivityService) RunNow(ctx context.Context, principal Principal, id string, revision int64) (database.ScheduleRun, error) {
	item, err := s.authorizedSchedule(ctx, principal, id, revision, accessperm.ServerSchedulesRun)
	if err != nil {
		return database.ScheduleRun{}, err
	}

	if item.Action == database.ScheduleActionPlugin && !item.PluginManual {
		return database.ScheduleRun{}, repository.ErrAccessDenied
	}

	run, err := s.Store.ClaimSchedule(ctx, id, time.Now(), &repository.ScheduleActor{UserID: principal.UserID, Revision: item.Revision, Scopes: principal.TokenScopes})
	if err != nil {
		return database.ScheduleRun{}, err
	}

	if run.Action == database.ScheduleActionPlugin {
		return run, nil
	}

	if err := s.process(ctx, run); err != nil {
		return database.ScheduleRun{}, err
	}

	return s.Store.Run(ctx, run.ID)
}

// attempt records and dispatches an explicitly requested retry.
func (s *ActivityService) attempt(ctx context.Context, principal Principal, old database.ScheduleRun) (database.ScheduleRun, error) {
	server, err := s.lifecycle.Servers.Get(ctx, old.ServerID)
	if err != nil {
		return database.ScheduleRun{}, err
	}

	now := time.Now().Unix()

	run := database.ScheduleRun{ID: rand.Text(), ScheduleID: old.ScheduleID, RetryOf: old.ID, ServerID: server.ID, ServerName: server.Name, Action: old.Action, UserID: principal.UserID, Username: principal.Username, State: execution.Dispatching, CreatedAt: now, StartedAt: now}

	run.AuthorizationScopes = principal.TokenScopes
	run.OnlyWhenRunning = old.OnlyWhenRunning

	if old.Action == model.ServerActionBackup {
		run.BackupMode = old.BackupMode.Normalized()

		run.BackupStopServer = old.BackupStopServer
	}

	if old.ScheduleID != "" {
		run.AuthorizationPermission = accessperm.ServerSchedulesRun
	}

	if err := s.Store.CreateRun(ctx, &run); err != nil {
		return database.ScheduleRun{}, err
	}

	if err := s.process(ctx, run); err != nil {
		return database.ScheduleRun{}, err
	}

	return s.Store.Run(ctx, run.ID)
}

// Retry creates a new tracked execution and never silently replays uncertain node work.
func (s *ActivityService) Retry(ctx context.Context, principal Principal, id string) (database.ScheduleRun, error) {
	old, err := s.Store.Run(ctx, id)
	if err != nil {
		return database.ScheduleRun{}, err
	}

	if old.Action == database.ScheduleActionPlugin {
		if !principal.CanManagePlugins() {
			return database.ScheduleRun{}, repository.ErrAccessDenied
		}

		return database.ScheduleRun{}, repository.ErrAccessInput
	}

	for _, required := range retryPermissions(old) {
		if err := s.authorize(ctx, principal, old.ServerID, required); err != nil {
			return database.ScheduleRun{}, err
		}
	}

	if !RetryableExecution(old) {
		return database.ScheduleRun{}, repository.ErrAccessInput
	}

	return s.attempt(ctx, principal, old)
}

func retryPermissions(run database.ScheduleRun) []model.PermissionID {
	action := accessperm.Action(run.Action)

	if run.ScheduleID != "" {
		return []model.PermissionID{action, accessperm.ServerSchedulesRun}
	}

	return []model.PermissionID{action}
}

// CanRetryOperation projects retry eligibility using effective server grants.
func CanRetryOperation(row repository.ExecutionRow, grants []model.PermissionID) bool {
	if !row.ServerExists || !RetryableExecution(row.ScheduleRun) {
		return false
	}

	for _, required := range retryPermissions(row.ScheduleRun) {
		if !slices.Contains(grants, required) {
			return false
		}
	}

	return true
}

// RetryableExecution shares lifecycle eligibility with history controls. Current
// actor and source permissions are still checked on every retry request.
func RetryableExecution(run database.ScheduleRun) bool {
	return run.PluginID == "" && slices.Contains([]execution.State{execution.Failed, execution.Interrupted}, run.State) && slices.Contains([]model.ServerAction{model.ServerActionInstall, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionBackup}, run.Action)
}

func (s *ActivityService) finish(ctx context.Context, run database.ScheduleRun, state execution.State, message string) error {
	return s.Store.FinishRun(ctx, run, state, message, time.Now())
}

func (s *ActivityService) checkExecution(ctx context.Context, run database.ScheduleRun) (Principal, error) {
	principal, err := s.principal(ctx, run.UserID)

	principal.ScopeLimit = run.AuthorizationScopes
	if err == nil {
		err = s.authorize(ctx, principal, run.ServerID, accessperm.Action(run.Action))
		if err == nil && run.ScheduleID != "" {
			required := run.AuthorizationPermission
			if required == "" {
				required = accessperm.ServerSchedulesManage
			}

			err = s.authorize(ctx, principal, run.ServerID, required)
		}
	}

	if err != nil {
		return principal, err
	}

	if run.PluginID != "" {
		if err := s.Store.CheckPluginOperation(ctx, run); err != nil {
			return principal, err
		}
	}

	server, err := s.lifecycle.Servers.Get(ctx, run.ServerID)
	if err != nil {
		return principal, err
	}

	if run.Action == model.ServerActionCommand && !server.ConsoleCommands {
		return principal, errConsoleCommandsUnsupported
	}

	node, err := s.lifecycle.Sparks.Get(ctx, server.SparkID)
	if err != nil {
		return principal, err
	}

	if node.Disabled {
		return principal, errSparkDisabled
	}

	if s.lifecycle.Sparks.connectivity != nil && !node.Connected {
		return principal, agents.ErrDisconnectedBeforeSend
	}

	return principal, err
}

// rejectAttempt records definite rejections. Unknown errors remain unhandled so
// callers can preserve the distinction between preflight and uncertain dispatch.
func (s *ActivityService) rejectAttempt(ctx context.Context, run database.ScheduleRun, err error) (bool, error) {
	state := execution.Failed

	var message string

	switch {
	case errors.Is(err, errConsoleCommandsUnsupported):
		message = "This game does not support console commands."
	case errors.Is(err, errServerNotRunning):
		state = execution.Skipped
		message = "This schedule only runs when the game is running and ready."
	case errors.Is(err, errServerNotReady):
		message = errServerNotReady.Error()
	case errors.Is(err, agents.ErrDisconnectedBeforeSend):
		message = "Spark became unavailable before dispatch."
	case errors.Is(err, errSparkDisabled):
		message = "Hosting Spark is disabled; execution was skipped."
	case errors.Is(err, repository.ErrJobActive):
		message = "Server is reserved by a transfer or copy; this execution was skipped."
	case errors.Is(err, repository.ErrServerDeleting):
		message = "Server deletion is pending; this execution was skipped."
	case errors.Is(err, repository.ErrPluginOperationExpired):
		message = "Plugin operation expired before dispatch."
	case errors.Is(err, ErrServerActive):
		message = "Server already has an active operation; this execution was skipped."
	case errors.Is(err, repository.ErrAccessDenied), errors.Is(err, repository.ErrAccessNotFound), errors.Is(err, ErrServerNotFound):
		message = "Execution permission was revoked or the server was removed."
	default:
		return false, nil
	}

	return true, s.finish(ctx, run, state, message)
}

func (s *ActivityService) process(ctx context.Context, run database.ScheduleRun) (err error) {
	if run.State != execution.Dispatching && run.State != execution.Queued {
		return s.pollExecution(ctx, run)
	}

	queued := run.State == execution.Queued

	principal, preflight := s.checkExecution(ctx, run)
	if queued {
		// Sparks reconnect after worker startup. Rotate offline work without
		// claiming it; checkExecution checks approval and expiry first.
		if errors.Is(preflight, agents.ErrDisconnectedBeforeSend) {
			return s.Store.TouchRun(ctx, run.ID)
		}

		// Reject expired or revoked operations even when all dispatchers
		// are busy. Leave ready work unclaimed until a slot is free.
		if preflight == nil && !s.promote(run.ServerID) {
			return s.Store.TouchRun(ctx, run.ID)
		}

		claimed, err := s.Store.ClaimPluginOperation(ctx, &run)
		if err != nil || !claimed {
			return err
		}
	}

	defer func() {
		if err == nil {
			return
		}

		// A claimed execution must not remain dispatching when its request
		// disconnects. Never replay a command whose acknowledgement was lost.
		record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()

		err = errors.Join(err, s.finish(record, run, execution.Interrupted, "Dispatch could not be confirmed; verify server state before retrying."))
	}()

	if err := s.Store.TouchRun(ctx, run.ID); err != nil {
		return err
	}

	if preflight != nil {
		if handled, rejectionErr := s.rejectAttempt(ctx, run, preflight); handled {
			return rejectionErr
		}

		return preflight
	}

	status, err := s.lifecycle.executeTracked(WithActor(ctx, principal), run)
	if err != nil {
		if queued && errors.Is(err, agents.ErrDisconnectedBeforeSend) {
			return s.Store.RequeuePluginOperation(ctx, run.ID)
		}

		if handled, rejectionErr := s.rejectAttempt(ctx, run, err); handled {
			return rejectionErr
		}

		return s.finish(ctx, run, execution.Interrupted, "Dispatch failed; verify server state before retrying.")
	}

	if status.Busy && run.Action != model.ServerActionCommand {
		if err := s.Store.UpdateRun(ctx, run.ID, execution.Running, "", time.Now()); err != nil {
			return err
		}
	}

	return s.observe(ctx, run, status)
}

func (s *ActivityService) pollExecution(ctx context.Context, run database.ScheduleRun) error {
	if err := s.Store.TouchRun(ctx, run.ID); err != nil {
		return err
	}

	status, err := s.lifecycle.Action(ctx, run.ServerID, model.ServerActionStatus)
	if err != nil {
		if time.Since(time.Unix(run.StartedAt, 0)) > 46*time.Minute {
			return s.finish(ctx, run, execution.Interrupted, "Could not confirm the result; verify server state before retrying.")
		}

		return nil
	}

	return s.observe(ctx, run, status)
}

func (s *ActivityService) observe(ctx context.Context, run database.ScheduleRun, status model.RuntimeStatus) error {
	if run.Action == model.ServerActionCommand {
		return s.finish(ctx, run, execution.Succeeded, "")
	}

	if status.OperationID != run.ID {
		return s.finish(ctx, run, execution.Interrupted, "The node reports a different operation; verify server state before retrying.")
	}

	if run.Action == model.ServerActionUpdateRuntime {
		if status.Busy {
			return nil
		}

		// Persist only known result keys, never registry output or Docker errors.
		switch status.RuntimeUpdateResult {
		case model.RuntimeUpdateRolledBack, model.RuntimeUpdateRollbackFailed:
			return s.finish(ctx, run, execution.Failed, "lifecycle.runtime."+string(status.RuntimeUpdateResult))
		}

		if status.OperationState == model.OperationInterrupted || status.ErrorCode == model.RuntimeOperationInterrupted {
			return s.finish(ctx, run, execution.Interrupted, "lifecycle.runtime.unconfirmed")
		}

		if status.Error != "" || status.ErrorCode != "" || status.OperationState == model.OperationFailed {
			return s.finish(ctx, run, execution.Failed, "lifecycle.runtime.failed")
		}

		switch status.RuntimeUpdateResult {
		case model.RuntimeUpdateUnchanged, model.RuntimeUpdateUpdated:
			return s.finish(ctx, run, execution.Succeeded, "lifecycle.runtime."+string(status.RuntimeUpdateResult))
		default:
			return s.finish(ctx, run, execution.Interrupted, "lifecycle.runtime.unconfirmed")
		}
	}

	if !status.Busy && status.ErrorCode == model.RuntimeOperationInterrupted {
		return s.finish(ctx, run, execution.Interrupted, "Node operation was interrupted.")
	}

	if status.Error != "" {
		return s.finish(ctx, run, execution.Failed, "Node operation failed; inspect server status and logs.")
	}

	if !status.Busy {
		return s.finish(ctx, run, execution.Succeeded, "")
	}

	return nil
}

// BeginManual records a directly requested mutation before dispatch while preserving the API contract.
func (s *ActivityService) BeginManual(ctx context.Context, serverID string, action model.ServerAction, content string) (database.ScheduleRun, error) {
	principal, ok := ctx.Value(actorKey{}).(Principal)
	if !ok {
		return database.ScheduleRun{}, errors.New("execution requires an authenticated actor")
	}

	server, err := s.lifecycle.Servers.Get(ctx, serverID)
	if err != nil {
		return database.ScheduleRun{}, err
	}

	run := database.ScheduleRun{ID: rand.Text(), ServerID: serverID, ServerName: server.Name, UserID: principal.UserID, Username: principal.Username, Action: action, Content: content, State: execution.Dispatching, CreatedAt: time.Now().Unix(), StartedAt: time.Now().Unix()}
	run.AuthorizationScopes = principal.TokenScopes

	if action == model.ServerActionBackup {
		run.BackupMode = model.BackupMode(content).Normalized()
	}

	return run, s.Store.CreateRun(ctx, &run)
}
