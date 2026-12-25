package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func (a *API) backupImportAccess(r *http.Request) service.BackupImportAccess {
	return service.BackupImportAccess{
		Owner:           currentUser(r).UserID,
		Refresh:         func() (service.Principal, error) { return a.requestPrincipal(r) },
		AuthorizeSource: func(id string) error { return a.authorizeArchiveSource(r, id) },
	}
}

func (a *API) authorizeArchiveSource(r *http.Request, id string) error {
	if id == "" {
		return nil
	}

	principal, err := a.requestPrincipal(r)
	if err != nil {
		return err
	}

	_, actions, err := a.archivePermissions(r.Context(), principal, id)
	if err != nil {
		return err
	}

	if !slices.Contains(actions, accessperm.ServerBackupsDownload) {
		return repository.ErrAccessDenied
	}

	return nil
}

func (a *API) backupImportsEnabled(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.backupImports == nil {
			writeError(w, service.ErrDeploymentUnavailable)
			return
		}

		next(w, r)
	}
}

func (a *API) prepareArchive(w http.ResponseWriter, r *http.Request) {
	if !currentUser(r).Allows(accessperm.ServersCreate) {
		writeError(w, repository.ErrAccessDenied)
		return
	}

	if !backupImportDeadline(w) {
		return
	}

	id := r.PathValue("backupID")

	row, err := a.backupImports.Backups.Store.ByID(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), service.BackupImportTimeout)
	defer cancel()

	token, err := a.backupImports.Sessions.Prepare(ctx, currentUser(r).UserID, row, func(ctx context.Context, offset int64) (model.FileResult, error) {
		if err := a.authorizeArchiveSource(r.WithContext(ctx), id); err != nil {
			return model.FileResult{}, err
		}

		return a.backupImports.Backups.ReadArchive(ctx, id, offset)
	})
	if err != nil {
		writeFileError(w, err)
		return
	}

	if !a.writeBackupPreview(w, r, token) {
		a.backupImports.Sessions.Cancel(currentUser(r).UserID, token)
	}
}

func (a *API) beginBackupImport(w http.ResponseWriter, r *http.Request) {
	var input service.BackupImportInput
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	token, err := a.backupImports.Begin(r.Context(), currentUser(r), input)
	if err != nil {
		writeFileError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]string{"token": token})
}

func (a *API) chunkBackupImport(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Offset int64  `json:"offset"`
		Data   []byte `json:"data"`
	}
	if !decodeRequest(w, r, &input, 2*model.FileLimit) {
		return
	}

	err := a.backupImports.Chunk(r.Context(), a.backupImportAccess(r), r.PathValue("token"), input.Offset, input.Data)
	if errors.Is(err, service.ErrAuthentication) {
		if currentUser(r).APITokenID != 0 {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}

		writeAuthError(w, err)

		return
	}

	if err != nil {
		writeFileError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, struct{}{})
}

func (a *API) cancelBackupImport(w http.ResponseWriter, r *http.Request) {
	a.backupImports.Sessions.Cancel(currentUser(r).UserID, r.PathValue("token"))
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) inspectBackupImport(w http.ResponseWriter, r *http.Request) {
	a.writeBackupPreview(w, r, r.PathValue("token"))
}

func (a *API) writeBackupPreview(w http.ResponseWriter, r *http.Request, token string) bool {
	if !backupImportDeadline(w) {
		return false
	}

	ctx, cancel := context.WithTimeout(r.Context(), service.BackupImportTimeout)
	defer cancel()

	preview, err := a.backupImports.Preview(ctx, currentUser(r), token, func(id string) error {
		return a.authorizeArchiveSource(r.WithContext(ctx), id)
	})
	if err != nil {
		writeFileError(w, err)
		return false
	}

	writeJSON(w, http.StatusOK, preview)

	return true
}

func (a *API) publishBackupImport(w http.ResponseWriter, r *http.Request) {
	if !backupImportDeadline(w) {
		return
	}

	id, token := r.PathValue("id"), r.PathValue("token")

	ctx, cancel := context.WithTimeout(r.Context(), service.BackupImportTimeout)
	defer cancel()

	name, err := a.backupImports.Publish(ctx, a.backupImportAccess(r.WithContext(ctx)), token, id)
	if err != nil {
		writeFileError(w, err)
		return
	}

	auditTarget(r, "server:"+id)
	writeJSON(w, http.StatusCreated, map[string]string{"name": name})
}

func backupImportDeadline(w http.ResponseWriter) bool {
	deadline := time.Now().Add(service.BackupImportTimeout + 10*time.Second)
	if err := http.NewResponseController(w).SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		writeError(w, err)
		return false
	}

	return true
}

func (a *API) createFromBackup(r *http.Request, input createServerInput) (model.Server, error) {
	if a.backupImports == nil {
		return model.Server{}, service.ErrDeploymentUnavailable
	}

	return a.backupImports.CreateServer(r.Context(), currentUser(r), input.BackupToken, input.ServerConfiguration, input.OwnerUserID, input.AllocatePortMappings, func(id string) error {
		return a.authorizeArchiveSource(r, id)
	})
}
