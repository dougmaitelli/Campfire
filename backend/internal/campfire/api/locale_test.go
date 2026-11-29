package api_test

import (
	"campfire/internal/campfire/service"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"campfire/internal/campfire/database"
)

func TestPortugueseValidationPreservesDefinitionData(t *testing.T) {
	f := newAccessFixture(t)

	const document = `{"unknown time zone":1,"unknown time zone":2}`

	body, err := json.Marshal(map[string]string{"definition": document})
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/api/v1/embers/preview", "/api/v1/embers"} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(string(body)))
		req.Header.Set("Accept-Language", "pt-BR")
		req.Header.Set("Content-Type", "application/json")

		w := httptest.NewRecorder()
		f.admin.ServeHTTP(w, req)

		const message = `Chave de definição duplicada: "unknown time zone".`

		if strings.HasSuffix(path, "/preview") {
			var preview service.EmberPreview
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil || preview.Definition != document || len(preview.Errors) != 1 || preview.Errors[0].Message != message {
				t.Fatal(w.Code, w.Body)
			}
		} else {
			var failure struct{ Code, Error string }
			if w.Code != http.StatusBadRequest || json.Unmarshal(w.Body.Bytes(), &failure) != nil || failure.Code != "ember.invalid" || failure.Error != "definition: "+message || w.Header().Get("Content-Language") != "pt" {
				t.Fatal(w.Code, w.Body)
			}
		}
	}
}

func TestProfileLanguageNegotiation(t *testing.T) {
	f := newAccessFixture(t)

	unsigned := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/sparks", nil)
	unsigned.Header.Set("Accept-Language", "pt-BR")

	w := httptest.NewRecorder()
	f.panel.ServeHTTP(w, unsigned)

	if w.Code != http.StatusUnauthorized || w.Header().Get("Content-Language") != "pt" {
		t.Fatal(w.Code, w.Body)
	}

	_, browser := f.user("lusophone", database.UserRole)
	for _, tc := range []struct {
		body   string
		status int
	}{{`{"language":"de"}`, 400}, {`{"language":"pt"}`, 200}} {
		res := request(browser, "PUT", "/api/v1/auth/profile", tc.body)
		if res.Code != tc.status {
			t.Fatal(res.Code, res.Body)
		}
	}

	for _, tc := range []struct{ header, lang string }{{"", "pt"}, {"de", "pt"}, {"en-US", "en"}} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/sparks", nil)
		req.Header.Set("Accept-Language", tc.header)

		res := httptest.NewRecorder()
		browser.ServeHTTP(res, req)

		var body struct{ Code, Error string }
		if res.Code != 403 || json.Unmarshal(res.Body.Bytes(), &body) != nil || body.Code != "access.denied" || body.Error != map[string]string{"pt": "Você não tem permissão para esta ação.", "en": "you do not have permission for this action"}[tc.lang] || res.Header().Get("Content-Language") != tc.lang {
			t.Fatal(tc, res.Code, res.Body, res.Header())
		}
	}
}
