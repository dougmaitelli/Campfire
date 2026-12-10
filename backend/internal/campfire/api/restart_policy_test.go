package api_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func TestRestartPolicyWritesOnOlderSpark(t *testing.T) {
	db, err := database.Open(t.Context(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	peer := &reinstallConnection{connected: true}
	sparks := service.NewSparkService(repository.NewSparkRepository(db.ORM()), peer)
	embers := service.NewEmberService(repository.NewEmberRepository(db.ORM()))
	servers := service.NewServerService(repository.NewServerRepository(db.ORM()), embers).WithSparks(sparks)
	handler := authenticatedTestAPI(t, db, api.New(sparks, embers, servers))
	_, _, input := serverFixture(t, handler)
	endpoint := "/api/v1/servers"
	send := func(method string, policy model.RestartPolicy, want int) model.Server {
		t.Helper()

		input.RestartPolicy = policy

		response := request(handler, method, endpoint, configJSON(t, input))
		if response.Code != want {
			t.Fatalf("%s %q: %d %s", method, policy, response.Code, response.Body)
		}

		var server model.Server
		if want < 300 {
			if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
				t.Fatal(err)
			}
		}

		return server
	}
	send("POST", model.RestartNever, http.StatusBadRequest)
	server := send("POST", "", http.StatusCreated)
	endpoint += "/" + server.ID

	send("PUT", model.RestartOnFailure, http.StatusBadRequest)

	peer.connected = false

	send("PUT", model.RestartNever, http.StatusOK)

	peer.connected = true
	input.Name = "Renamed"

	if saved := send("PUT", "", http.StatusOK); saved.RestartPolicy != model.RestartNever {
		t.Fatal(saved)
	}

	send("PUT", model.RestartOnFailure, http.StatusBadRequest)
	send("PUT", model.RestartUnlessStopped, http.StatusOK)
}
