package api

import (
	"net/http"
	"slices"

	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func (a *API) platformPermission(permission model.PermissionID, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).Allows(permission) {
			writeError(w, repository.ErrAccessDenied)
			return
		}

		next(w, r)
	}
}

func (a *API) checkServerPermission(r *http.Request, action model.PermissionID) error {
	permissions, err := a.access.ServerPermissions(r.Context(), currentUser(r), r.PathValue("id"))
	if err != nil {
		return err
	}

	if !slices.Contains(permissions, accessperm.ServerView) {
		return service.ErrServerNotFound
	}

	if action == "" || !slices.Contains(permissions, action) {
		return repository.ErrAccessDenied
	}

	return nil
}

func (a *API) requireServer(w http.ResponseWriter, r *http.Request, action model.PermissionID) bool {
	if err := a.checkServerPermission(r, action); err != nil {
		writeError(w, err)
		return false
	}

	return true
}

func (a *API) serverOwner(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.requireServer(w, r, accessperm.ServerView) {
			return
		}

		allowed, err := a.access.CanManageServer(r.Context(), currentUser(r), r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}

		if !allowed {
			writeError(w, repository.ErrAccessDenied)
			return
		}

		next(w, r)
	}
}

func (a *API) serverPermission(permission model.PermissionID, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.requireServer(w, r, permission) {
			return
		}

		next(w, r)
	}
}
