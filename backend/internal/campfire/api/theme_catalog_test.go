package api_test

import (
	"campfire/internal/campfire/api"
	"campfire/internal/campfire/themes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPublicThemeCatalogIsOptionalAndRevalidates(t *testing.T) {
	var catalog themes.Catalog

	const path = "/api/v1/public/themes"

	read := func(handler http.Handler, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
		r.Header.Set("If-None-Match", tag)

		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		return w
	}
	panel := api.New(nil, nil, nil)

	empty := read(panel.Handler(), "")
	if empty.Code != 200 || empty.Body.String() != "[]" {
		t.Fatal(empty.Code, empty.Body)
	}

	builtins, err := themes.CompileBuiltins()
	if err != nil {
		t.Fatal(err)
	}

	if err := catalog.Register("snow.json", themes.Manifest{Version: 1, Name: "Snow", Base: builtins[0].ID, Tokens: map[string]string{}}); err != nil {
		t.Fatal(err)
	}

	handler := panel.WithThemeCatalog(catalog).Handler()

	fresh := read(handler, empty.Header().Get("ETag"))
	if fresh.Code != 200 || fresh.Header().Get("ETag") == "" {
		t.Fatal(fresh.Code, fresh.Header())
	}

	if cached := read(handler, fresh.Header().Get("ETag")); cached.Code != 304 || cached.Body.Len() != 0 {
		t.Fatal(cached.Code, cached.Body)
	}
}
