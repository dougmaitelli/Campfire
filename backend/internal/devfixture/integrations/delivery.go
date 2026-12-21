//go:build !production

package integrations

import (
	"encoding/json"
	"net/http"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/serverevents"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

// DeliveryHandler publishes isolated events for browser tests of the real queue.
func DeliveryHandler(db *gorm.DB) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != "/__test/integrations/event" && r.URL.Path != "/__test/integrations/game-event") || r.Header.Get("X-Campfire-E2E") != "integration" {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		// The delivery workers use wall time, independent of the fixed seed data.
		now := time.Now()

		if r.URL.Path == "/__test/integrations/game-event" {
			var input struct {
				ServerID string          `json:"server_id"`
				Event    model.GameEvent `json:"event"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input) != nil || (model.GamePublication{Version: 1, Event: &input.Event}).Validate() != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			server, err := repository.NewServerRepository(db).Get(r.Context(), input.ServerID)
			if err != nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}

			if err := repository.NewGameEventRepository(db).Append(r.Context(), server.SparkID, server.ID, input.Event, now, limits.DefaultGameEventRetention, limits.DefaultGameEventLimit); err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}

			w.WriteHeader(http.StatusNoContent)

			return
		}

		var event serverevents.Event
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&event) != nil || event.Validate() != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		if err := repository.NewIntegrationRepository(db).RouteEvent(r.Context(), event, now); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	})
}
