package api

import (
	"net/http"

	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
)

func (a *API) panelUpdateStatus(w http.ResponseWriter, r *http.Request) {
	principal := currentUser(r)
	if !principal.Admin || !principal.Allows(accessperm.AllAccess) {
		writeError(w, repository.ErrAccessDenied)
		return
	}

	writeJSON(w, http.StatusOK, struct {
		AvailableVersion string `json:"available_version,omitempty"`
	}{AvailableVersion: service.AvailablePanelVersion(r.Context())})
}
