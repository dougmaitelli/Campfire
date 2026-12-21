package api

import (
	"net/http"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/limits"
)

func (a *API) personalHistory(w http.ResponseWriter, r *http.Request) {
	p := currentUser(r)
	if p.UserID <= 0 || p.APITokenID != 0 {
		writeError(w, repository.ErrAccessDenied)
		return
	}

	days := a.activity.Retention.AuditDays

	var since int64
	if days > 0 {
		since = a.now().Add(-time.Duration(days) * limits.Day).Unix()
	}

	items, err := a.activity.Store.PersonalHistory(r.Context(), p.UserID, since)
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		Items         []repository.PersonalAction `json:"items"`
		RetentionDays int                         `json:"retention_days"`
	}{items, days})
}

func (a *API) sparkDiagnostics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	probe, err := a.sparks.Diagnostics(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, probe)
}
