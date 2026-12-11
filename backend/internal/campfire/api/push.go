package api

import (
	"errors"
	"net/http"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/webpush"
)

func (a *API) pushEnabled(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.push == nil {
			writePushError(w, webpush.ErrUnavailable)
			return
		}

		next(w, r)
	}
}

func (a *API) pushPublicKey(w http.ResponseWriter, _ *http.Request) {
	key, err := a.push.PublicKey()
	if err != nil {
		writePushError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"public_key": key})
}

func (a *API) subscribePush(w http.ResponseWriter, r *http.Request) {
	var sub webpush.Subscription
	if !decodeRequest(w, r, &sub, 8192) {
		return
	}

	if err := a.push.Subscribe(r.Context(), currentUser(r).UserID, browserToken(r), sub); err != nil {
		writePushError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (a *API) unsubscribePush(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Endpoint string `json:"endpoint"`
	}
	if !decodeRequest(w, r, &input, 8192) {
		return
	}

	if err := a.push.Unsubscribe(r.Context(), currentUser(r).UserID, browserToken(r), input.Endpoint); err != nil {
		writePushError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func writePushError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, webpush.ErrInvalidSubscription):
		writeMessage(w, http.StatusBadRequest, localizedError("push.subscription"), nil)
	case errors.Is(err, repository.ErrPushEndpointConflict):
		writeMessage(w, http.StatusConflict, localizedError("push.conflict"), nil)
	case errors.Is(err, repository.ErrPushSession):
		writeMessage(w, http.StatusUnauthorized, credentials, nil)
	case errors.Is(err, webpush.ErrUnavailable):
		writeMessage(w, http.StatusServiceUnavailable, localizedError("push.unavailable"), nil)
	default:
		writeError(w, err)
	}
}
