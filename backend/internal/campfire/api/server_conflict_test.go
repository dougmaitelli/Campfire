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
	for _, lang := range []string{"en", "pt-BR"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/servers", strings.NewReader(configJSON(t, configuration)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Language", lang)

		w := httptest.NewRecorder()
		f.admin.ServeHTTP(w, req)

		var result struct{ Code, Error string }
		if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Code != "server.name_conflict" || result.Error == "" || w.Header().Get("Content-Language") != lang {
			t.Fatal(w.Code, w.Body, w.Header())
		}
	}

	configuration.Ports[0].HostPort--
	configuration.CPULimit = 2
	configuration.MemoryMB = 2048
	configuration.DiskMB = 20480

	for lang, messages := range map[string][]string{
		"en":    {"name already exists", "CPU capacity", "memory capacity", "disk capacity"},
		"pt-BR": {"Já existe um servidor", "capacidade de CPU", "memória suficiente", "espaço em disco"},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/servers", strings.NewReader(configJSON(t, configuration)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Language", lang)

		response := httptest.NewRecorder()
		f.admin.ServeHTTP(response, req)

		if response.Code != http.StatusConflict || response.Header().Get("Content-Language") != lang {
			t.Fatal(response.Code, response.Body, response.Header())
		}

		for _, message := range append(messages, `"code":"server.conflict"`, "25565/tcp") {
			if !strings.Contains(response.Body.String(), message) {
				t.Error("API discarded conflict details", lang, message, response.Body)
			}
		}
	}
}
