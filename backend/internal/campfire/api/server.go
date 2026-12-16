package api

import (
	"campfire/internal/campfire/database"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func (a *API) syncServerConfiguration(w http.ResponseWriter, r *http.Request) {
	var input struct{}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	if a.deployment == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	receipt, err := a.deployment.Sync(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, receipt)
}

type createServerInput struct {
	model.ServerConfiguration
	OwnerUserID          int64  `json:"owner_user_id"`
	BackupToken          string `json:"backup_token,omitempty"`
	AllocatePortMappings []int  `json:"allocate_port_mappings,omitempty"`
}

func (a *API) createServer(w http.ResponseWriter, r *http.Request) {
	var input createServerInput
	if !decodeRequest(w, r, &input, 1<<20) {
		return
	}

	if len(input.AllocatePortMappings) > 0 && !currentUser(r).Allows(accessperm.SparksManage) {
		writeError(w, repository.ErrAccessDenied)
		return
	}

	var (
		server model.Server
		err    error
	)
	if input.BackupToken != "" {
		server, err = a.createFromBackup(r, input)
	} else if err = a.checkHiddenVariables(r, input.ServerConfiguration, ""); err == nil {
		server, err = a.createOwnedServer(r, input)
	}

	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Location", "/api/v1/servers/"+server.ID)

	server.Permissions, err = a.access.ServerPermissions(r.Context(), currentUser(r), server.ID)
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "server:"+server.ID)
	a.writeServer(w, r, http.StatusCreated, server)
}

func (a *API) createOwnedServer(r *http.Request, input createServerInput) (model.Server, error) {
	ownerID, err := a.access.ServerCreationOwner(r.Context(), currentUser(r), input.OwnerUserID, input.SparkID)
	if err != nil {
		return model.Server{}, err
	}

	return a.servers.CreateOwned(r.Context(), input.ServerConfiguration, ownerID, input.AllocatePortMappings...)
}

func (a *API) updateServer(w http.ResponseWriter, r *http.Request) {
	var input model.ServerConfiguration
	if !decodeRequest(w, r, &input, 1<<20) {
		return
	}

	if err := a.checkHiddenVariables(r, input, r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}

	server, err := a.servers.Update(r.Context(), r.PathValue("id"), input)
	if err != nil {
		writeError(w, err)
		return
	}

	server.Permissions, err = a.access.ServerPermissions(r.Context(), currentUser(r), server.ID)
	if err != nil {
		writeError(w, err)
		return
	}

	a.writeServer(w, r, http.StatusOK, server)
}

func (a *API) applyServerEmber(w http.ResponseWriter, r *http.Request) {
	var input struct {
		model.ServerConfiguration
		ExpectedEmberID       string `json:"expected_ember_id"`
		ExpectedEmberRevision string `json:"expected_ember_revision"`
	}
	if !decodeRequest(w, r, &input, 1<<20) {
		return
	}

	if err := a.checkHiddenVariables(r, input.ServerConfiguration, ""); err != nil {
		writeError(w, err)
		return
	}

	server, err := a.servers.ApplyEmber(r.Context(), r.PathValue("id"), input.ExpectedEmberID, input.ServerConfiguration, input.ExpectedEmberRevision)
	if err != nil {
		writeError(w, err)
		return
	}

	server.Permissions, err = a.access.ServerPermissions(r.Context(), currentUser(r), server.ID)
	if err != nil {
		writeError(w, err)
		return
	}

	auditTarget(r, "server:"+server.ID+" ember:"+input.ExpectedEmberID+" -> "+server.EmberID)
	a.writeServer(w, r, http.StatusOK, server)
}

func (a *API) listServers(w http.ResponseWriter, r *http.Request) {
	servers, err := a.servers.ListVisible(r.Context(), currentUser(r))
	if err != nil {
		writeError(w, err)
		return
	}

	if a.deployment != nil {
		for i := range servers {
			servers[i].Status = a.deployment.CachedState(servers[i].ID)
		}
	}

	visible := make([]model.Server, 0, len(servers))
	if err := a.access.ApplyServerPermissions(r.Context(), currentUser(r), servers); err != nil {
		writeError(w, err)
		return
	}

	for _, server := range servers {
		if slices.Contains(server.Permissions, accessperm.ServerView) {
			visible = append(visible, server)
		}
	}

	writeJSON(w, http.StatusOK, visible)
}

func (a *API) serverSummaryPage(w http.ResponseWriter, r *http.Request) {
	request, ok := pageRequest(w, r)
	if !ok {
		return
	}

	page, err := a.access.ServerSummaryPage(r.Context(), currentUser(r), request)
	if err != nil {
		writeError(w, err)
		return
	}

	for i := range page.Items {
		if a.deployment == nil {
			page.Items[i].Status = model.RuntimeStateNotInstalled
		} else {
			page.Items[i].Status = a.deployment.CachedState(page.Items[i].ID)
		}
	}

	writeJSON(w, http.StatusOK, page)
}

func (a *API) getServer(w http.ResponseWriter, r *http.Request) {
	server, err := a.servers.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}

	if a.deployment != nil {
		server.Status = a.deployment.CachedState(server.ID)
	}

	server.Permissions, err = a.access.ServerPermissions(r.Context(), currentUser(r), server.ID)
	if err != nil {
		writeError(w, err)
		return
	}

	a.writeServer(w, r, http.StatusOK, server)
}

func (a *API) deleteServer(w http.ResponseWriter, r *http.Request) {
	if a.deployment != nil {
		if err := a.deployment.Delete(r.Context(), r.PathValue("id")); err != nil {
			writeFileError(w, err)
			return
		}

		w.WriteHeader(http.StatusNoContent)

		return
	}

	if err := a.servers.Delete(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (a *API) serverAction(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Action                     model.ServerAction  `json:"action"`
		Backup                     string              `json:"backup,omitempty"`
		Mode                       model.ReinstallMode `json:"mode,omitempty"`
		BackupMode                 model.BackupMode    `json:"backup_mode,omitempty"`
		ExpectedDeploymentRevision json.RawMessage     `json:"expected_deployment_revision"`
	}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	switch input.Action {
	case model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionUpdateRuntime, model.ServerActionReinstall, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionBackup, model.ServerActionRestore:
	default:
		writeError(w, service.ErrInvalidServer)
		return
	}

	auditOperation(r, audit.ResourceAction("server", string(input.Action)))

	if !a.requireServer(w, r, accessperm.Action(input.Action)) {
		return
	}

	if input.Mode != "" && (input.Action != model.ServerActionReinstall || (input.Mode != model.ReinstallKeep && input.Mode != model.ReinstallClean)) {
		writeError(w, service.ErrInvalidServer)
		return
	}

	if input.Action != model.ServerActionUpdateRuntime && input.ExpectedDeploymentRevision != nil {
		writeError(w, service.ErrInvalidServer)
		return
	}

	if a.deployment == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	var status model.RuntimeStatus

	if (input.BackupMode != "" && input.Action != model.ServerActionBackup) || (input.Action == model.ServerActionUpdateRuntime && input.Backup != "") {
		writeError(w, service.ErrInvalidServer)
		return
	}

	var err error

	switch input.Action {
	case model.ServerActionBackup:
		status, err = a.deployment.Backup(r.Context(), r.PathValue("id"), input.BackupMode)
	case model.ServerActionRestore:
		status, err = a.deployment.Restore(r.Context(), r.PathValue("id"), input.Backup)
	case model.ServerActionReinstall:
		status, err = a.deployment.Reinstall(r.Context(), r.PathValue("id"), input.Mode)
	case model.ServerActionUpdateRuntime:
		var expected string
		if input.ExpectedDeploymentRevision != nil && json.Unmarshal(input.ExpectedDeploymentRevision, &expected) != nil {
			writeError(w, service.ErrInvalidServer)
			return
		}

		status, err = a.deployment.UpdateRuntime(r.Context(), r.PathValue("id"), expected)
	default:
		status, err = a.deployment.Action(r.Context(), r.PathValue("id"), input.Action)
	}

	if err != nil {
		writeFileError(w, err)
		return
	}

	writeJSON(w, http.StatusAccepted, status)
}

func (a *API) serverConsole(w http.ResponseWriter, r *http.Request) {
	if a.deployment == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	var input struct {
		Command string `json:"command"`
	}
	if r.Method == http.MethodPost && !decodeRequest(w, r, &input, 8192) {
		return
	}

	status, err := a.deployment.Console(r.Context(), r.PathValue("id"), input.Command, r.Method == http.MethodGet)
	if err != nil {
		writeError(w, err)
		return
	}

	if r.Method == http.MethodPost {
		// Dispatch succeeded: a disconnected client must not cancel the history write,
		// and a storage error must not prompt a retry of an already executed command.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()

		if err := a.servers.ConsoleLibrary().RecordConsole(ctx, &database.ConsoleHistory{ServerID: r.PathValue("id"), Username: currentUser(r).Username, Command: input.Command}); err != nil {
			slog.Warn("could not record sent console command", "server", r.PathValue("id"))
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}

func (a *API) serverStatus(w http.ResponseWriter, r *http.Request) {
	if a.deployment == nil {
		writeError(w, service.ErrDeploymentUnavailable)
		return
	}

	status, err := a.deployment.Action(r.Context(), r.PathValue("id"), model.ServerActionStatus)
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}
