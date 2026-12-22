package api

import (
	"net/http"

	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
)

// WithPanelUpdates supplies the cached release notice for administrators.
func (a *API) WithPanelUpdates(availableVersion func() string) *API {
	a.panelVersion = availableVersion
	return a
}

func (a *API) panelUpdateStatus(w http.ResponseWriter, r *http.Request) {
	principal := currentUser(r)
	if !principal.Admin || !principal.Allows(accessperm.AllAccess) {
		writeError(w, repository.ErrAccessDenied)
		return
	}

	var status struct {
		AvailableVersion string `json:"available_version,omitempty"`
	}

	if a.panelVersion != nil {
		status.AvailableVersion = a.panelVersion()
	}

	writeJSON(w, http.StatusOK, status)
}
