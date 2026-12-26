package api

import (
	"net/http"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
)

func (a *API) pluginPages(w http.ResponseWriter, r *http.Request) {
	pages, err := a.plugins.Pages(r.Context(), currentUser(r), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, pages)
}

func pluginPageTarget(r *http.Request) repository.PageTarget {
	return repository.PageTarget{
		ServerID: r.PathValue("id"), PluginID: r.PathValue("pluginID"),
		PageID: r.PathValue("pageID"), Revision: r.Header.Get("X-Plugin-Revision"),
	}
}

func (a *API) pluginPageDocument(w http.ResponseWriter, r *http.Request) {
	// Bound concurrent archive verification, expansion and response buffers.
	select {
	case a.pageLoads <- struct{}{}:
		defer func() { <-a.pageLoads }()
	default:
		writeError(w, plugins.ErrUnavailable)
		return
	}

	document, err := a.plugins.PageDocument(r.Context(), currentUser(r), pluginPageTarget(r))
	if err != nil {
		writeError(w, err)
		return
	}

	// Never serve executable HTML or assets from the panel's origin.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	writeJSON(w, http.StatusOK, struct {
		HTML string `json:"html"`
	}{document})
}

func (a *API) pluginPageServer(w http.ResponseWriter, r *http.Request) {
	info, err := a.plugins.PageServer(r.Context(), currentUser(r), pluginPageTarget(r))
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, info)
}
