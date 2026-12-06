package api

import (
	"campfire/internal/campfire/service"
	"net/http"
	"strconv"
)

func (a *API) consoleHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	rows, err := a.servers.ConsoleLibrary().ConsoleHistory(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, rows)
}
func (a *API) consoleSnippets(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	id := r.PathValue("id")
	ctx := r.Context()
	store := a.servers.ConsoleLibrary()

	switch r.Method {
	case http.MethodGet:
		rows, err := store.ConsoleSnippets(ctx, id)
		if err != nil {
			writeError(w, err)
			return
		}

		writeJSON(w, http.StatusOK, rows)
	case http.MethodPost:
		var input struct {
			Name    string `json:"name"`
			Command string `json:"command"`
		}
		if !decodeRequest(w, r, &input, 32768) {
			return
		}

		row, err := a.servers.SaveSnippet(ctx, id, input.Name, input.Command)
		if err != nil {
			writeError(w, err)
			return
		}

		writeJSON(w, http.StatusCreated, row)
	case http.MethodDelete:
		n, err := strconv.ParseInt(r.PathValue("snippet"), 10, 64)
		if err != nil || n <= 0 {
			writeError(w, service.ErrInvalidServer)
			return
		}

		if err := store.DeleteConsoleSnippet(ctx, id, n); err != nil {
			writeError(w, err)
			return
		}

		writeJSON(w, http.StatusOK, struct{}{})
	}
}
