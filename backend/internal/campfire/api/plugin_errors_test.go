package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/plugins"
)

func TestPluginErrorResponses(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{plugins.ErrInvalid, http.StatusBadRequest, "plugin.invalid"},
		{plugins.ErrScope, http.StatusBadRequest, "plugin.scope_unavailable"},
		{plugins.ErrQueueFull, http.StatusConflict, "plugin.queue_full"},
		{plugins.ErrManualLimit, http.StatusTooManyRequests, "plugin.manual_limit"},
		{plugins.ErrRevision, http.StatusPreconditionFailed, "plugin.conflict"},
		{plugins.ErrConflict, http.StatusConflict, "plugin.conflict"},
		{plugins.ErrNotFound, http.StatusNotFound, "plugin.not_found"},
		{plugins.ErrModuleUnavailable, http.StatusServiceUnavailable, "plugin.module_unavailable"},
		{plugins.ErrUnavailable, http.StatusServiceUnavailable, "plugin.unavailable"},
		{plugins.ErrUpdateBusy, http.StatusServiceUnavailable, "plugin.update_busy"},
		{plugins.ErrUpdateTimeout, http.StatusGatewayTimeout, "plugin.update_timeout"},
		{plugins.ErrStorageCommitUnknown, http.StatusInternalServerError, "internal"},
		// Plugin categories take priority over other domains and over join order.
		{errors.Join(repository.ErrAccessDenied, plugins.ErrConflict, plugins.ErrQueueFull), http.StatusConflict, "plugin.queue_full"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			for _, lang := range []string{locale.English, "pt-BR"} {
				tr := locale.For(lang)

				want := map[string]string{"code": tc.code, "error": tr.Text(tc.code)}
				for _, err := range []error{tc.err, fmt.Errorf("private plugin configuration: %w", tc.err)} {
					w := httptest.NewRecorder()
					writeError(&languageWriter{ResponseWriter: w, selected: tr}, err)

					var got map[string]string
					if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
						t.Fatal(err)
					}

					if w.Code != tc.status || w.Header().Get("Content-Language") != lang || !maps.Equal(got, want) {
						t.Fatalf("%v: got %d %s %v, want %d %s %v", err, w.Code, w.Header().Get("Content-Language"), got, tc.status, lang, want)
					}
				}
			}
		})
	}
}

func TestPluginErrorCatalogIdentity(t *testing.T) {
	wrapped := fmt.Errorf("private path: %w", plugins.ErrModuleUnavailable)
	if _, ok := exactCatalogError(wrapped); ok {
		t.Fatal("wrapper matched as an exact catalog entry")
	}

	if m, ok := catalogError(wrapped); !ok || m.code != "plugin.module_unavailable" {
		t.Fatalf("missing specific module translation: %+v", m)
	}
}
