package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
)

func TestPluginConfigurationUpdateConsent(t *testing.T) {
	f := newAccessFixture(t)
	s := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
	t.Cleanup(s.Close)
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithPlugins(s))

	const (
		path     = "/api/v1/plugins/test.updates/configuration"
		manifest = `{"schema":1,"api_version":1,"name":"Updates","id":"test.updates","update_url":"https://example.org/latest","permissions":["events.game"],"version":"1.0.0","settings":[{"key":"channel","type":"string"}]}`
	)

	view, err := s.Install(t.Context(), pluginArchive(t, manifest))
	if err != nil {
		t.Fatal(err)
	}

	check := func(automatic bool) {
		t.Helper()

		status, err := s.Updates.List(t.Context())
		if err != nil || len(status) != 1 || status[0].Revision != view.Revision || status[0].Automatic != automatic {
			t.Fatal("unexpected update consent or revision", status, err)
		}
	}

	config := `{"digest":"` + view.Digest + `","settings":{"channel":"game"},"server_ids":[]`
	reviewed := withPluginRevision(admin, view.Revision)
	expectAccess(t, reviewed, "PUT", path, strings.Replace(config, `[]`, `["missing"]`, 1)+`,"automatic":true}`, http.StatusBadRequest)
	check(false)

	save := func(body string) {
		t.Helper()

		response := request(withPluginRevision(admin, view.Revision), "PUT", path, body)
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil {
			t.Fatal(response.Code, response.Body)
		}
	}

	save(config + `,"automatic":true}`)
	check(true)

	if view.Settings["channel"] != "game" {
		t.Fatal("consent saved without the configuration", view)
	}

	expectAccess(t, reviewed, "PUT", path, config+`,"automatic":false}`, http.StatusPreconditionFailed)
	save(config + `}`)
	check(true)

	revision := view.Revision

	save(config + `,"automatic":false}`)
	check(false)

	if view.Revision != revision {
		t.Fatal("changing only consent replaced the installation revision")
	}
}

func TestPluginUpdateAPI(t *testing.T) {
	f := newAccessFixture(t)
	s := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
	t.Cleanup(s.Close)
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithPlugins(s))

	const (
		base     = "/api/v1/plugins"
		path     = base + "/test.updates"
		manifest = `{"schema":1,"api_version":1,"name":"Updates","id":"test.updates","update_url":"https://example.org/latest","permissions":["events.game"],"version":"1.0.0"}`
	)

	view, err := s.Install(t.Context(), pluginArchive(t, manifest))
	if err != nil {
		t.Fatal(err)
	}

	candidate := pluginArchive(t, strings.Replace(manifest, "1.0.0", "2.0.0", 1))
	calls := 0

	s.Updates.WithFetcher(func(ctx context.Context, _ string) ([]byte, error) {
		calls++

		if calls == 1 {
			// Consent changes after discovery read the installation.
			if _, err := s.Configure(ctx, view.Manifest.ID, view.Revision, plugins.Config{Digest: view.Digest, Automatic: new(false)}); err != nil {
				t.Fatal(err)
			}
		}

		if candidate == nil {
			return nil, errors.New("publisher secret")
		}

		return candidate, nil
	})

	reviewed := withPluginRevision(admin, view.Revision)
	expectAccess(t, admin, "POST", path+"/check-update", `{}`, http.StatusPreconditionRequired)
	expectAccess(t, withPluginRevision(admin, "stale"), "POST", path+"/check-update", `{}`, http.StatusPreconditionFailed)
	expectAccess(t, reviewed, "POST", path+"/check-update", `{"url":"https://another.example.com"}`, http.StatusBadRequest)
	expectAccess(t, reviewed, "PUT", path+"/configuration", `{"digest":"`+view.Digest+`","settings":{},"server_ids":[],"automatic":true}`, http.StatusOK)
	expectAccess(t, reviewed, "POST", path+"/download-update", `{"digest":"unknown"}`, http.StatusConflict)

	if calls != 0 {
		t.Fatal("invalid requests or changing preference contacted publisher")
	}

	response := request(reviewed, "POST", path+"/check-update", `{}`)

	var check plugins.UpdateStatus
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &check) != nil || !check.Available || check.Version != "2.0.0" || check.Digest == "" || check.Automatic {
		t.Fatal("missing release or stale automatic checks", response.Code, response.Body)
	}

	response = request(admin, "GET", base+"/updates", "")

	var list []plugins.UpdateStatus
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &list) != nil || len(list) != 1 || list[0] != check || strings.Contains(response.Body.String(), "example.org") {
		t.Fatal("check status not persisted or leaked URL", response.Code, response.Body)
	}

	body := `{"digest":"` + check.Digest + `"}`

	req := httptest.NewRequestWithContext(t.Context(), "POST", path+"/download-update", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	download := &pluginUploadRecorder{ResponseRecorder: httptest.NewRecorder()}
	start := time.Now()

	reviewed.ServeHTTP(download, req)

	if download.writeDeadline.Before(start.Add(2*time.Minute)) || download.writeDeadline.After(time.Now().Add(2*time.Minute)) {
		t.Fatal("download deadline", download.writeDeadline)
	}

	response = download.ResponseRecorder
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/zip" || response.Header().Get("Cache-Control") != "no-store" || !bytes.Equal(response.Body.Bytes(), candidate) {
		t.Fatal("review did not receive exact ZIP", response.Code)
	}

	candidate = pluginArchive(t, strings.Replace(manifest, "1.0.0", "2.0.1", 1))
	expectAccess(t, reviewed, "POST", path+"/download-update", body, http.StatusConflict)

	candidate = nil
	response = request(reviewed, "POST", path+"/check-update", `{}`)

	var failed plugins.UpdateStatus
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &failed) != nil || failed.Error == "" || failed.Available || strings.Contains(response.Body.String(), "publisher secret") || strings.Contains(failed.Error, "plugin.update_") {
		t.Fatal("unsafe or untranslated error status", response.Code, response.Body)
	}

	item, err := s.Get(t.Context(), view.Manifest.ID)
	if err != nil || item.Revision != view.Revision || item.Digest != view.Digest || item.State != view.State {
		t.Fatal("discovery changed the installation", item, err)
	}
}
