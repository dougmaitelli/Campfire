package api

import (
	"net/http"
	"time"

	"campfire/internal/campfire/plugins"
)

func (a *API) listPluginUpdates(w http.ResponseWriter, r *http.Request) {
	items, err := a.plugins.Updates.List(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}

	for i := range items {
		items[i].Error = pluginDiagnostic(w, items[i].Error)
	}

	writeJSON(w, http.StatusOK, items)
}

func (a *API) checkPluginUpdate(w http.ResponseWriter, r *http.Request) {
	var input struct{}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	status, err := a.plugins.Updates.Check(r.Context(), r.PathValue("id"), r.Header.Get(pluginRevision))
	if err != nil {
		writeError(w, err)
		return
	}

	status.Error = pluginDiagnostic(w, status.Error)
	writeJSON(w, http.StatusOK, status)
}

func (a *API) setPluginUpdateChecks(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Automatic *bool `json:"automatic"`
	}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	if input.Automatic == nil {
		writeError(w, plugins.ErrInvalid)
		return
	}

	status, err := a.plugins.Updates.SetAutomatic(r.Context(), r.PathValue("id"), r.Header.Get(pluginRevision), *input.Automatic)
	if err != nil {
		writeError(w, err)
		return
	}

	status.Error = pluginDiagnostic(w, status.Error)
	writeJSON(w, http.StatusOK, status)
}

func (a *API) downloadPluginUpdate(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Digest string `json:"digest"`
	}
	if !decodeRequest(w, r, &input, 1024) {
		return
	}

	// Bound retained ZIPs even when a slow client is still reading one.
	select {
	case a.pluginUploads <- struct{}{}:
		defer func() { <-a.pluginUploads }()
	default:
		writeError(w, plugins.ErrUnavailable)
		return
	}

	data, err := a.plugins.Updates.Download(r.Context(), r.PathValue("id"), r.Header.Get(pluginRevision), input.Digest)
	if err != nil {
		writeError(w, err)
		return
	}

	// Give the client the same transfer window as a manual package upload.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(pluginTransferTimeout))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="update.campfire-plugin"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}
