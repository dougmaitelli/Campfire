package api

import (
	"net/http"
	"slices"
	"strconv"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/recurrence"
	"campfire/internal/shared/model"
)

func (a *API) listSchedules(w http.ResponseWriter, r *http.Request) {
	p := currentUser(r)

	items, err := a.activity.Store.Schedules(r.Context(), p.UserID, p.Admin, r.URL.Query().Get("server_id"))
	if err != nil {
		writeError(w, err)
		return
	}

	visible := items[:0]
	for _, item := range items {
		if item.Action == database.ScheduleActionPlugin && !p.CanManagePlugins() {
			continue
		}

		permissions, err := a.access.ServerPermissions(r.Context(), p, item.ServerID)
		if err == nil && slices.Contains(permissions, accessperm.ServerSchedulesRead) {
			visible = append(visible, item)
		}
	}

	writeJSON(w, http.StatusOK, visible)
}

func (a *API) previewSchedule(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Cron     string `json:"cron_expression"`
		TimeZone string `json:"time_zone"`
	}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	next, err := recurrence.Next(input.Cron, input.TimeZone, a.now(), 3)
	if err != nil {
		writeValidation(w, "schedule.cron", err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"next_runs": next})
}

// Zero selects the latest definition. A supplied precondition must be one
// quoted positive revision; never treat an invalid tag as an unconditional write.
func scheduleRevision(w http.ResponseWriter, r *http.Request) (int64, bool) {
	tags := r.Header.Values("If-Match")
	if len(tags) == 0 || r.PathValue("scheduleID") == "" {
		return 0, true
	}

	tag := tags[0]
	if len(tags) == 1 && len(tag) >= 3 && tag[0] == '"' && tag[len(tag)-1] == '"' && tag[1] >= '1' && tag[1] <= '9' {
		if revision, err := strconv.ParseInt(tag[1:len(tag)-1], 10, 64); err == nil {
			return revision, true
		}
	}

	writeMessage(w, http.StatusBadRequest, localizedError("schedule.invalid_revision"), nil)

	return 0, false
}

func (a *API) saveSchedule(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ServerID         string             `json:"server_id"`
		Name             string             `json:"name"`
		Action           model.ServerAction `json:"action"`
		PluginID         string             `json:"plugin_id"`
		PluginAction     string             `json:"plugin_action"`
		PluginDigest     string             `json:"plugin_digest"`
		Command          string             `json:"command"`
		Enabled          bool               `json:"enabled"`
		OnlyWhenRunning  bool               `json:"only_when_running"`
		BackupMode       model.BackupMode   `json:"backup_mode,omitempty"`
		BackupStopServer bool               `json:"backup_stop_server"`
		InitialBackup    bool               `json:"initial_backup"`
		Cron             string             `json:"cron_expression"`
		NextRunAt        int64              `json:"next_run_at"`
		TimeZone         string             `json:"time_zone"`
	}
	if !decodeRequest(w, r, &input, 8192) {
		return
	}

	revision, ok := scheduleRevision(w, r)
	if !ok {
		return
	}

	id := r.PathValue("scheduleID")

	item, err := a.activity.Save(r.Context(), currentUser(r), database.Schedule{
		ID: id, Revision: revision, ServerID: input.ServerID, Name: input.Name, Action: input.Action, Command: input.Command,
		PluginID: input.PluginID, PluginAction: input.PluginAction, PluginDigest: input.PluginDigest,
		InitialBackup: input.InitialBackup, BackupStopServer: input.BackupStopServer, BackupMode: input.BackupMode,
		CronExpression: input.Cron, NextRunAt: input.NextRunAt, TimeZone: input.TimeZone,
		OnlyWhenRunning: input.OnlyWhenRunning, Enabled: input.Enabled,
	}, id == "")
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "schedule:"+item.ID)

	status := http.StatusOK
	if id == "" {
		status = http.StatusCreated
	}

	writeJSON(w, status, item)
}

func (a *API) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	revision, ok := scheduleRevision(w, r)
	if !ok {
		return
	}

	if err := a.activity.Remove(r.Context(), currentUser(r), r.PathValue("scheduleID"), revision); err != nil {
		writeError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (a *API) setScheduleEnabled(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	if input.Enabled == nil {
		writeError(w, repository.ErrAccessInput)
		return
	}

	revision, ok := scheduleRevision(w, r)
	if !ok {
		return
	}

	item, err := a.activity.SetEnabled(r.Context(), currentUser(r), r.PathValue("scheduleID"), revision, *input.Enabled)
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "schedule:"+item.ID)
	writeJSON(w, http.StatusOK, item)
}

func (a *API) runSchedule(w http.ResponseWriter, r *http.Request) {
	revision, ok := scheduleRevision(w, r)
	if !ok {
		return
	}

	run, err := a.activity.RunNow(r.Context(), currentUser(r), r.PathValue("scheduleID"), revision)
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "server:"+run.ServerID)
	run.Trigger = execution.Manual
	writeJSON(w, http.StatusAccepted, run)
}

func (a *API) listExecutions(w http.ResponseWriter, r *http.Request) {
	p := currentUser(r)

	request, ok := pageRequest(w, r)
	if !ok {
		return
	}

	all, err := a.access.CanReadAllScheduleExecutions(r.Context(), p)
	if err != nil {
		writeError(w, err)
		return
	}

	scope := repository.ExecutionAccess{AllServers: all, IncludePlugins: p.CanManagePlugins()}
	if !scope.AllServers {
		servers, err := a.servers.ListVisible(r.Context(), p)
		if err != nil {
			writeError(w, err)
			return
		}

		if err := a.access.ApplyServerPermissions(r.Context(), p, servers); err != nil {
			writeError(w, err)
			return
		}

		for _, server := range servers {
			if slices.Contains(server.Permissions, accessperm.ServerSchedulesRead) {
				scope.ServerIDs = append(scope.ServerIDs, server.ID)
			}
		}
	}

	items, err := a.activity.Store.ExecutionPage(r.Context(), scope, r.URL.Query().Get("server_id"), r.URL.Query().Get("schedule_id"), request)
	if err != nil {
		writeError(w, err)
		return
	}

	for i := range items.Items {
		run := &items.Items[i]

		run.Trigger = execution.Scheduled
		if run.AuthorizationPermission == accessperm.ServerSchedulesRun || run.RetryOf != "" {
			run.Trigger = execution.Manual
		}

		if run.Action == database.ScheduleActionPlugin {
			run.Message = pluginDiagnostic(w, run.Message)
		}
	}

	writeJSON(w, http.StatusOK, items)
}

func (a *API) retryExecution(w http.ResponseWriter, r *http.Request) {
	run, err := a.activity.Retry(r.Context(), currentUser(r), r.PathValue("runID"))
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "server:"+run.ServerID)
	run.Trigger = execution.Manual
	writeJSON(w, http.StatusAccepted, run)
}

func (a *API) listAudit(w http.ResponseWriter, r *http.Request) {
	request, ok := pageRequest(w, r)
	if !ok {
		return
	}

	items, err := a.activity.Store.AuditPage(r.Context(), r.URL.Query().Get("action"), r.URL.Query().Get("target"), request)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, items)
}

func (a *API) activityEnabled(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.activity == nil {
			writeError(w, repository.ErrAccessNotFound)
			return
		}

		next(w, r)
	}
}
