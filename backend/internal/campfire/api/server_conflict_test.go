package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServerConflictResponsePreservesAllSpecificCauses(t *testing.T) {
	f := newAccessFixture(t)
	_, _, configuration := serverFixture(t, f.admin)
	expectAccess(t, f.admin, "POST", "/api/v1/servers", configJSON(t, configuration), http.StatusCreated)

	configuration.Ports[0].HostPort++
	for _, tc := range []struct{ lang, message string }{{"en", "A server with this name already exists."}, {"pt", "Já existe um servidor com esse nome."}} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/servers", strings.NewReader(configJSON(t, configuration)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Language", tc.lang)

		w := httptest.NewRecorder()
		f.admin.ServeHTTP(w, req)

		var result struct{ Code, Error string }
		if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Code != "server.name_conflict" || result.Error != tc.message || w.Header().Get("Content-Language") != tc.lang {
			t.Fatal(w.Code, w.Body, w.Header())
		}
	}

	configuration.Ports[0].HostPort--
	configuration.CPULimit = 2
	configuration.MemoryMB = 2048
	configuration.DiskMB = 20480

	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, configuration))
	if response.Code != http.StatusConflict {
		t.Fatal(response.Code, response.Body)
	}

	for _, message := range []string{`"code":"server.conflict"`, "name already exists", "CPU capacity", "memory capacity", "disk capacity", "25565/tcp"} {
		if !strings.Contains(response.Body.String(), message) {
			t.Error("API discarded conflict details", message, response.Body)
		}
	}
}
