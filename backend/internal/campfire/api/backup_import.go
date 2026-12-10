package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

// Source access is checked again when using a prepared receipt, not just when
// its preview was opened. The receipt is never an alternate authorization grant.
func (a *API) authorizeImportSource(r *http.Request, upload *service.BackupUpload) error {
	if !upload.FromLibrary {
		return nil
	} // Owner-bound bytes supplied by this uploader.

	return a.authorizeArchiveSource(r, upload.BackupID)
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

func (a *API) authorizeBackupUpload(r *http.Request, target string) error {
	if a.deployment == nil {
		return service.ErrDeploymentUnavailable
	}

	return a.backupImports.AuthorizeUpload(r.Context(), currentUser(r), target)
}

func (a *API) beginBackupImport(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ServerID  string `json:"server_id"`
		Size      int64  `json:"size"`
		Name      string `json:"name"`
		StoreOnly bool   `json:"store_only"`
	}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	if input.StoreOnly && input.ServerID != "" {
		writeError(w, repository.ErrAccessInput)
		return
	}

	if err := a.authorizeBackupUpload(r, input.ServerID); err != nil {
		writeError(w, err)
		return
	}

	input.Name = strings.TrimSpace(input.Name)
	if !utf8.ValidString(input.Name) || utf8.RuneCountInString(input.Name) > limits.ResourceNameLength || strings.ContainsFunc(input.Name, unicode.IsControl) {
		writeError(w, repository.ErrAccessInput)
		return
	}

	token, err := a.backupImports.Sessions.Begin(currentUser(r).UserID, input.ServerID, input.Size, a.deployment.UploadLimit())
	if err != nil {
		writeFileError(w, err)
		return
	}

	_ = a.backupImports.Sessions.With(currentUser(r).UserID, token, func(upload *service.BackupUpload) error {
		upload.OriginalName = input.Name
		upload.LibraryOnly = input.StoreOnly

		return nil
	})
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

	err := a.backupImports.Sessions.With(currentUser(r).UserID, r.PathValue("token"), func(upload *service.BackupUpload) error {
		if err := a.authorizeBackupUpload(r, upload.Target); err != nil {
			return err
		}

		return upload.Chunk(input.Offset, input.Data)
	})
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

	var name string

	err := a.backupImports.Sessions.With(currentUser(r).UserID, token, func(upload *service.BackupUpload) error {
		authorize := func() error {
			principal, err := a.requestPrincipal(r.WithContext(ctx))
			if err != nil {
				return err
			}

			if err := a.authorizeImportSource(r.WithContext(ctx), upload); err != nil {
				return err
			}

			permissions, err := a.access.ServerPermissions(ctx, principal, id)
			if err != nil {
				return err
			}

			for _, permission := range permissions {
				if permission == accessperm.ServerBackupsCreate {
					return nil
				}
			}

			return repository.ErrAccessDenied
		}
		if err := upload.Publish(ctx, a.deployment, id, authorize); err != nil {
			return err
		}

		name = upload.Name

		return nil
	})
	if err != nil {
		writeFileError(w, err)
		return
	}

	auditDetail(r, "backup.import", "server:"+id)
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
