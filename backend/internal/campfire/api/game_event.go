package api

import (
	"net/http"
	"strconv"
	"strings"

	"campfire/internal/campfire/database/repository"
)

func (a *API) gameEventFilterOptions(w http.ResponseWriter, r *http.Request) {
	if a.deployment == nil || a.deployment.Games == nil || a.deployment.Games.Events == nil {
		writeMessage(w, http.StatusServiceUnavailable, eventsUnavailable, nil)
		return
	}

	options, err := a.deployment.Games.Events.Store.FilterOptions(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, options)
}

func (a *API) gameEvents(w http.ResponseWriter, r *http.Request) {
	if a.deployment == nil || a.deployment.Games == nil || a.deployment.Games.Events == nil {
		writeMessage(w, http.StatusServiceUnavailable, eventsUnavailable, nil)
		return
	}

	request, ok := pageRequest(w, r)
	if !ok {
		return
	}

	query := repository.GameEventQuery{Limit: request.Size, Type: r.URL.Query().Get("type"), Search: r.URL.Query().Get("search"), Fields: map[string]string{}}

	for name, values := range r.URL.Query() {
		if !strings.HasPrefix(name, "data.") {
			continue
		}

		if len(values) != 1 {
			writeMessage(w, http.StatusBadRequest, duplicateEventFilter, nil)
			return
		}

		query.Fields[strings.TrimPrefix(name, "data.")] = values[0]
	}

	for name, target := range map[string]*int64{"from": &query.From, "to": &query.To} {
		if raw := r.URL.Query().Get(name); raw != "" {
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || value < 1 || value > 253402300799 {
				writeMessage(w, http.StatusBadRequest, invalidEventRange, nil)
				return
			}

			*target = value
		}
	}

	if query.From > 0 && query.To > 0 && query.From >= query.To || !query.ValidFilters() {
		writeMessage(w, http.StatusBadRequest, invalidEventFilter, nil)
		return
	}

	page, err := a.deployment.Games.Events.Store.List(r.Context(), r.PathValue("id"), query, request)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, page)
}
