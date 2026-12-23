package api

import (
	"net/http"
	"strings"

	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
)

// WithPanelUpdates supplies the cached release notice for administrators.
func (a *API) WithPanelUpdates(availableVersion func() string) *API {
	a.panelVersion = availableVersion
	return a
}

func (a *API) panelChangelog(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Version string `json:"version"`
		Tab     string `json:"tab"`
	}

	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	if input.Tab == "" || len(input.Tab) > 64 || strings.Trim(input.Tab, "0123456789abcdef-") != "" {
		writeMessage(w, http.StatusBadRequest, invalidJSON, nil)
		return
	}

	notes, err := a.auth.Changelog(r.Context(), currentUser(r), input.Version, input.Tab, r.Method == http.MethodPut)
	if err != nil {
		writeError(w, err)
		return
	}

	if notes == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	writeJSON(w, http.StatusOK, notes)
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
