package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"campfire/internal/campfire/plugins"
)

func (a *API) pluginWebhookHandler() http.HandlerFunc {
	limit := newPublicRequestLimit()

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		if !limit.acquire() {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)

			return
		}
		defer limit.release()

		if a.plugins == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}

		if r.ContentLength > plugins.MaxWebhookBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}

		req, ok := webhookHeaders(r)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))

		var data bytes.Buffer
		if r.ContentLength > 0 {
			data.Grow(int(r.ContentLength) + bytes.MinRead)
		}

		if _, err := data.ReadFrom(http.MaxBytesReader(w, r.Body, plugins.MaxWebhookBytes)); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			} else {
				w.WriteHeader(http.StatusBadRequest)
			}

			return
		}

		req.Body = data.Bytes()

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		err := a.plugins.Webhook(ctx, &req)
		switch {
		case err == nil:
			w.WriteHeader(http.StatusAccepted)
		case errors.Is(err, plugins.ErrConflict):
			w.WriteHeader(http.StatusUnauthorized)
		case errors.Is(err, plugins.ErrInvalid):
			w.WriteHeader(http.StatusBadRequest)
		case errors.Is(err, plugins.ErrQueueFull):
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
}

func webhookHeaders(r *http.Request) (plugins.WebhookRequest, bool) {
	timestamps := r.Header.Values("X-Campfire-Timestamp")
	deliveries := r.Header.Values("X-Campfire-Delivery")
	signatures := r.Header.Values("X-Campfire-Signature")

	// The signed path contains only canonical unescaped identifier segments.
	if r.URL.RawPath != "" || len(timestamps) != 1 || len(timestamps[0]) > 19 || len(deliveries) != 1 || len(signatures) != 1 {
		return plugins.WebhookRequest{}, false
	}

	timestamp, err := strconv.ParseInt(timestamps[0], 10, 64)
	if err != nil || timestamps[0] != strconv.FormatInt(timestamp, 10) {
		return plugins.WebhookRequest{}, false
	}

	return plugins.WebhookRequest{
		PluginID: r.PathValue("id"), ActionID: r.PathValue("actionID"), ServerID: r.PathValue("serverID"),
		Timestamp: timestamp, Signature: signatures[0], Webhook: plugins.Webhook{DeliveryID: deliveries[0]},
	}, true
}
