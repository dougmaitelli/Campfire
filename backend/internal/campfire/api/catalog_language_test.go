package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/campfire/locale"
	"campfire/internal/shared/locales"
	"campfire/internal/shared/validation"
)

func TestAdditionalLanguageNeedsOnlyACatalog(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, locales.Files); err != nil {
		t.Fatal(err)
	}

	// ISO 639 reserves qaa for local use; it does not identify a real language.
	const testTag = "qaa"
	if locale.Supported(testTag) {
		t.Fatal("the test locale must not ship in the embedded catalogs")
	}

	fixture, err := os.ReadFile("testdata/locales/" + testTag + ".json")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, testTag+".json"), fixture, 0600); err != nil {
		t.Fatal(err)
	}

	registry, err := locale.Load(os.DirFS(dir), ".")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		msg        errorText
		want, lang string
	}{
		{"api error", invalidJSON, "[TEST:INVALID_JSON]", testTag},
		{"validation", errorText{code: "ember.invalid", detail: validation.New("definition.duplicate_key", "example"), fallback: `duplicate definition key "example"`}, `[TEST:DUPLICATE "example"]`, testTag},
		{"missing source key", errorText{code: "test.unknown"}, "internal server error", "en"},
		{"untranslated key", credentials, "sign in with valid account credentials", "en"},
		{"raw provider message", errorText{code: "remote", detail: errors.New("request.invalid_json"), fallback: "request.invalid_json"}, "request.invalid_json", "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := withLanguages(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeMessage(w, http.StatusBadRequest, tc.msg, nil) }), registry.Negotiate)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.Header.Set("Accept-Language", testTag+"-CA,en;q=0.5")

			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)

			var body struct{ Error, Code string }
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}

			if body.Code != tc.msg.code || body.Error != tc.want || w.Header().Get("Content-Language") != tc.lang {
				t.Fatal(w.Header(), body)
			}
		})
	}

	tr := registry.Negotiate("", testTag)

	title, body := tr.Notification(&locale.Notification{Key: "resource", Name: "Europe", Code: "memory", Value: 70.5, Threshold: 75}, "original title", "original body")
	if title != "[TEST:ALERT Europe / TEST_RAM]" || body != "[TEST:RESOURCE TEST_RAM 70.5% / 75.0%]" {
		t.Fatal(title, body)
	}
}
