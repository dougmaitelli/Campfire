package api_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/secretstore"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func TestPluginRoutesRequireAdministratorSession(t *testing.T) {
	f := newAccessFixture(t)
	_, member := f.user("plugin-reader", database.UserRole)
	other, _ := f.user("plugin-admin", database.AdminRole)
	_, preview := previewAs(t, f.admin, other.ID)
	_, token := createTestAPIToken(t, f.admin, `["*"]`)
	bearer := bearerAPI(f.panel, token)

	const base = "/api/v1/plugins"
	expectAccess(t, f.panel, "GET", base, "", http.StatusUnauthorized)
	expectAccess(t, f.admin, "GET", base, "", http.StatusServiceUnavailable)

	for _, route := range []struct{ method, suffix string }{
		{"GET", ""}, {"GET", "/test.events"}, {"GET", "/test.events/activity"},
		{"GET", "/updates"}, {"POST", "/test.events/check-update"},
		{"POST", "/test.events/download-update"},
		{"GET", "/actions/options?server_id=first"}, {"POST", "/test.events/actions/report"},
		{"POST", "/preview"}, {"POST", ""}, {"PUT", "/test.events/package"},
		{"PUT", "/test.events/configuration"}, {"POST", "/test.events/rollback"},
		{"POST", "/test.events/enable"}, {"POST", "/test.events/disable"},
		{"POST", "/test.events/activity/1/retry"},
		{"DELETE", "/test.events"},
	} {
		for _, handler := range []http.Handler{member, preview, bearer} {
			expectAccess(t, handler, route.method, base+route.suffix, "", http.StatusForbidden)
		}
	}
}

func withPluginRevision(handler http.Handler, revision string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			r.Header.Set("X-Plugin-Revision", revision)
		} else {
			r.Header.Set("If-Match", `"`+revision+`"`)
		}

		handler.ServeHTTP(w, r)
	})
}

func pluginArchive(t *testing.T, manifest string) []byte {
	t.Helper()

	return pluginArchiveWithAssets(t, manifest, map[string]string{})
}

func pluginArchiveWithAssets(t *testing.T, manifest string, files map[string]string) []byte {
	t.Helper()

	var data bytes.Buffer

	archive := zip.NewWriter(&data)
	files["manifest.json"] = manifest
	// One memory page and a handle() export that returns success.
	files["plugin.wasm"] = "\x00asm\x01\x00\x00\x00\x01\x05\x01\x60\x00\x01\x7f\x03\x02\x01\x00\x05\x04\x01\x01\x01\x01" +
		"\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x00\x0a\x06\x01\x04\x00\x41\x00\x0b"

	for name, content := range files {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	return data.Bytes()
}

func TestServerPluginActions(t *testing.T) {
	var (
		deployment *service.ServerLifecycleService
		activity   *service.ActivityService
	)

	f := newAccessFixtureWithServices(t, true, func(d *service.ServerLifecycleService, a *service.ActivityService) {
		deployment, activity = d, a
	})
	_, _, input := serverFixture(t, f.admin)
	createServer := func() string {
		t.Helper()

		response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

		var server model.Server
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
			t.Fatal(response.Code, response.Body)
		}

		return server.ID
	}

	server := createServer()
	input.Name, input.Ports[0].HostPort = "Second", 25566
	other := createServer()

	const (
		base = "/api/v1/servers/"
		list = "/plugins/actions"
		run  = "/plugins/test.events/actions/report"
	)

	path := base + server
	expectAccess(t, f.admin, "GET", path+list, "", http.StatusServiceUnavailable)
	expectAccess(t, f.admin, "POST", path+run, "", http.StatusServiceUnavailable)

	ctx := t.Context()
	setup := service.NewPluginService(f.db.ORM(), t.TempDir(), deployment)
	t.Cleanup(setup.Close)

	view, err := setup.Install(ctx, pluginArchive(t, `{"schema":1,"id":"test.events","name":"Events","version":"1.0.0","api_version":1,
		"actions":[{"id":"report","name":"Report","description":"Send report","triggers":["manual","schedule"],"suggested_cron":"0 3 * * *"},
		{"id":"daily","name":"Daily","triggers":["schedule"]},{"id":"hook","name":"Hook","triggers":["webhook"]}]}`))
	if err != nil {
		t.Fatal(err)
	}

	view, err = setup.Configure(ctx, view.Manifest.ID, view.Revision, plugins.Config{
		ServerIDs: []string{server, other},
		Settings:  plugins.Settings{plugins.WebhookSecretKey: "private-webhook-key-with-32-bytes"},
	})
	if err != nil {
		t.Fatal(err)
	}

	stale := view.Revision

	view, err = setup.Enable(ctx, view.Manifest.ID, stale, plugins.Approval{Digest: view.Digest})
	if err != nil {
		t.Fatal(err)
	}

	panel := api.New(nil, nil, nil).WithActivity(activity).WithPlugins(setup)
	admin := authenticatedTestAPI(t, f.db, panel)
	f.panel = panel.Handler()
	user, member := f.user("plugin-runner", database.UserRole)
	response := request(f.admin, "POST", "/api/v1/roles", `{"name":"Reporter","scope":"server","permissions":["server.view"]}`)

	var role service.RoleView
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &role) != nil {
		t.Fatal(response.Code, response.Body)
	}

	expectAccess(t, f.admin, "POST", path+"/access/grants", fmt.Sprintf(`{"username":%q,"access_role_id":%d}`, user.Username, role.ID), http.StatusNoContent)

	denied := func(handler http.Handler, endpoint string, code int) {
		t.Helper()
		expectAccess(t, handler, "GET", endpoint+list, "", code)
		expectAccess(t, withPluginRevision(handler, view.Revision), "POST", endpoint+run, "", code)
	}

	denied(member, path, http.StatusForbidden)

	assertRejected := func(status int) {
		t.Helper()

		target := "server:" + server + " plugin:test.events action:report"

		var count int64
		if err := f.db.ORM().Model(&database.AuditEvent{}).
			Where("action = ? AND outcome = ? AND user_id = ? AND status = ? AND target = ?", "plugin.run", audit.Failed, user.ID, status, target).
			Count(&count).Error; err != nil || count != 1 {
			t.Fatal("rejected request lost its caller or action target", status, count, err)
		}
	}
	assertRejected(http.StatusForbidden)

	history := request(member, "GET", "/api/v1/auth/profile/history", "")
	if history.Code != http.StatusOK || !strings.Contains(history.Body.String(), "server:"+server) || strings.Contains(history.Body.String(), "test.events") {
		t.Fatal("personal history disclosed a denied plugin or lost the server", history.Code)
	}

	expectAccess(t, f.admin, "PUT", fmt.Sprintf("/api/v1/roles/%d", role.ID), `{"name":"Reporter","scope":"server","permissions":["server.plugins.run"]}`, http.StatusOK)
	denied(member, base+other, http.StatusNotFound)

	_, preview := previewAs(t, admin, user.ID)
	_, token := createTestAPIToken(t, member, `["*"]`)

	denied(preview, path, http.StatusForbidden)
	denied(bearerAPI(f.panel, token), path, http.StatusForbidden)

	reviewed := withPluginRevision(member, view.Revision)
	expectAccess(t, member, "GET", "/api/v1/plugins/actions/options?server_id="+server, "", http.StatusForbidden)
	expectAccess(t, reviewed, "POST", "/api/v1/plugins/test.events/actions/report", fmt.Sprintf(`{"server_id":%q}`, server), http.StatusForbidden)
	expectAccess(t, reviewed, "POST", "/api/v1/plugins/test.events/activity/1/retry", `{}`, http.StatusForbidden)

	response = request(member, "GET", path+list, "")

	var options []struct {
		ID       string `json:"plugin_id"`
		Name     string `json:"plugin_name"`
		Revision string `json:"revision"`
		Actions  []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"actions"`
	}

	decoder := json.NewDecoder(response.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&options); err != nil || response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" ||
		len(options) != 1 || options[0].ID != view.Manifest.ID || options[0].Name != "Events" || options[0].Revision != view.Revision ||
		len(options[0].Actions) != 1 || options[0].Actions[0].ID != "report" || options[0].Actions[0].Name != "Report" || options[0].Actions[0].Description != "Send report" {
		t.Fatal("expected only public manual action fields", response.Code, err, options)
	}

	expectAccess(t, withPluginRevision(member, ""), "POST", path+run, "", http.StatusBadRequest)
	expectAccess(t, withPluginRevision(member, stale), "POST", path+run, "", http.StatusPreconditionFailed)
	expectAccess(t, reviewed, "POST", path+"/plugins/test.events/actions/daily", "", http.StatusConflict)
	expectAccess(t, reviewed, "POST", path+"/plugins/test.events/actions/hook", "", http.StatusConflict)

	const unverified = "private-credential"

	expectAccess(t, reviewed, "POST", path+"/plugins/test.events/actions/"+unverified, "", http.StatusConflict)
	expectAccess(t, reviewed, "POST", path+"/plugins/"+unverified+"/actions/report", "", http.StatusConflict)
	expectAccess(t, withPluginRevision(admin, view.Revision), "POST", "/api/v1/plugins/"+unverified+"/actions/report", fmt.Sprintf(`{"server_id":%q}`, server), http.StatusConflict)

	var leaked int64
	if err := f.db.ORM().Model(&database.AuditEvent{}).Where("target LIKE ?", "%"+unverified+"%").Count(&leaked).Error; err != nil || leaked != 0 {
		t.Fatal("audit retained unverified identifiers", leaked, err)
	}

	expectAccess(t, member, "POST", path+run, "", http.StatusAccepted)

	var runs []database.PluginRun
	if err := f.db.ORM().Find(&runs).Error; err != nil || len(runs) != 1 || runs[0].Type != "manual.report" ||
		runs[0].ServerID != server || runs[0].ActionUserID != user.ID || runs[0].State != plugins.RunPending {
		t.Fatal("expected one pending manual action under the delegated user", err)
	}

	runID, ok := strings.CutPrefix(runs[0].EventID, "action:")
	target := "plugin:test.events action:report server:" + server + " run:" + runID

	event := assertAuditOutcome(t, f, "plugin.run", audit.Accepted, target)
	if !ok || runID == "" || event.Target != target || event.UserID == nil || *event.UserID != user.ID {
		t.Fatal("audit record did not identify the delegated caller and invocation")
	}

	assertRejected(http.StatusPreconditionFailed)

	for range 9 {
		expectAccess(t, reviewed, "POST", path+run, "", http.StatusAccepted)
	}

	limited := request(reviewed, "POST", path+run, "")
	if limited.Code != http.StatusTooManyRequests || !strings.Contains(limited.Body.String(), "plugin.manual_limit") {
		t.Fatal("manual action limit was not reported", limited.Code, limited.Body)
	}
}

func TestPluginLoginCallbackOrigin(t *testing.T) {
	const path = "/api/v1/plugins/example.login"

	data := pluginArchive(t, `{"schema":1,"id":"example.login","name":"Team ID","version":"1.0.0","api_version":1,"permissions":["auth.provider","events.power"],"auth_provider":{"issuer":"https://login.example.org"}}`)
	for _, tc := range []struct{ publicURL, callback string }{
		{"https://Panel.example.test:443/", "https://panel.example.test/api/v1/auth/plugins/example.login/callback"},
		{"http://[0:0:0:0:0:0:0:1]:8080/", "http://[::1]:8080/api/v1/auth/plugins/example.login/callback"},
		{"http://192.168.1.10:8080", ""},
		{"", ""},
	} {
		t.Run(tc.publicURL, func(t *testing.T) {
			ctx := t.Context()
			f := newAccessFixture(t)
			manager := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
			t.Cleanup(manager.Close)
			origin := testOrigin(t, tc.publicURL)
			f.auth.WithLoginSource(service.PluginLogins(origin.URL, nil))

			if err := f.auth.ConfigureLoginProviders(ctx, service.OIDCConfig{PublicURL: tc.publicURL}); err != nil {
				t.Fatal(err)
			}

			session, token, err := f.auth.Login(ctx, "admin", testAdminPassword, "")
			if err != nil {
				t.Fatal(err)
			}

			f.panel = api.New(nil, nil, nil).WithPlugins(manager).WithAuthentication(f.auth, origin).Handler()
			admin := f.browser(token, session.CSRF)

			installed, err := manager.Install(ctx, data)
			if err != nil {
				t.Fatal(err)
			}

			view := func(response *httptest.ResponseRecorder) string {
				t.Helper()

				var result struct {
					Revision string `json:"revision"`
					Callback string `json:"auth_callback_url"`
				}
				if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Callback != tc.callback ||
					(tc.callback == "" && strings.Contains(response.Body.String(), `"auth_callback_url"`)) {
					t.Fatalf("want callback %q, got %d %s", tc.callback, response.Code, response.Body)
				}

				return result.Revision
			}
			revision := view(request(admin, "GET", path, ""))
			config := `{"settings":{"_auth_client_id":"campfire"},"server_ids":[]}`
			revision = view(request(withPluginRevision(admin, revision), "PUT", path+"/configuration", config))
			approval := fmt.Sprintf(`{"digest":%q,"permissions":["auth.provider","events.power"],"hosts":[]}`, installed.Digest)
			view(request(withPluginRevision(admin, revision), "POST", path+"/enable", approval))

			response := request(f.panel, "GET", "/api/v1/auth/session", "")

			var state struct {
				Providers []service.LoginOption `json:"login_providers"`
			}
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &state) != nil {
				t.Fatal("session unavailable", response.Code)
			}

			listed := slices.ContainsFunc(state.Providers, func(option service.LoginOption) bool { return option.ID == installed.Manifest.ID })
			if listed != (tc.callback != "") {
				t.Fatalf("provider listed: %v, callback: %q", listed, tc.callback)
			}
		})
	}
}

func TestPluginLifecycleWithoutIfMatch(t *testing.T) {
	f := newAccessFixture(t)
	s := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
	t.Cleanup(s.Close)
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithPlugins(s))

	const (
		path     = "/api/v1/plugins/test.lifecycle"
		manifest = `{"schema":1,"api_version":1,"id":"test.lifecycle","name":"Lifecycle","version":"1.0.0","permissions":["events.game"]}`
	)

	view, err := s.Install(t.Context(), pluginArchive(t, manifest))
	if err != nil {
		t.Fatal(err)
	}

	approval := fmt.Sprintf(`{"digest":%q,"permissions":["events.game"],"hosts":[]}`, view.Digest)
	archive := pluginArchive(t, strings.Replace(manifest, "1.0.0", "2.0.0", 1))
	req := httptest.NewRequestWithContext(t.Context(), "PUT", path+"/package", bytes.NewReader(archive))
	req.Header.Set("Content-Type", "application/zip")

	response := httptest.NewRecorder()
	admin.ServeHTTP(response, req)

	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil || view.Manifest.Version != "2.0.0" {
		t.Fatal("package replacement failed", response.Code, response.Body)
	}

	// Omitting the precondition must not approve a different package.
	expectAccess(t, admin, "POST", path+"/enable", approval, http.StatusConflict)
	expectAccess(t, admin, "POST", path+"/rollback", `{}`, http.StatusOK)
	expectAccess(t, withPluginRevision(admin, view.Revision), "POST", path+"/enable", approval, http.StatusPreconditionFailed)
	expectAccess(t, admin, "POST", path+"/enable", approval, http.StatusOK)
	expectAccess(t, admin, "DELETE", path, "", http.StatusConflict)
	expectAccess(t, admin, "POST", path+"/disable", `{}`, http.StatusOK)
	expectAccess(t, admin, "DELETE", path, "", http.StatusNoContent)
	expectAccess(t, admin, "GET", path, "", http.StatusNotFound)
}

func TestPluginConfigurationJSONTypes(t *testing.T) {
	f := newAccessFixture(t)
	s := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
	t.Cleanup(s.Close)
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithPlugins(s))

	const path = "/api/v1/plugins/test.typed"

	view, err := s.Install(t.Context(), pluginArchive(t, `{
		"schema":1,"api_version":1,"id":"test.typed","name":"Typed","version":"1.0.0",
		"permissions":["events.game"],"settings":[
			{"key":"active","type":"boolean","required":true},
			{"key":"limit","type":"integer","required":true},
			{"key":"label","type":"string"},
			{"key":"token","type":"secret"}
		]}`))
	if err != nil {
		t.Fatal(err)
	}

	body := func(settings string) string {
		return `{"settings":{` + settings + `},"server_ids":[]}`
	}

	reviewed := withPluginRevision(admin, view.Revision)
	for _, invalid := range []string{
		`"active":"false"`, `"active":0`, `"active":null`, `"limit":"7"`, `"limit":""`, `"limit":true`,
		`"limit":1.5`, `"limit":1e3`, `"limit":9223372036854775808`, `"limit":-9223372036854775809`,
		`"label":12`, `"label":{}`, `"token":false`, `"token":[]`, `"token":null`,
	} {
		expectAccess(t, reviewed, "PUT", path+"/configuration", body(invalid), http.StatusBadRequest)
	}

	for _, values := range []string{
		`"active":false,"limit":0,"label":"123"`,
		`"active":true,"limit":9223372036854775807,"label":"false"`,
		`"active":false,"limit":-9223372036854775808`,
	} {
		var want map[string]json.RawMessage
		if err := json.Unmarshal([]byte("{"+values+"}"), &want); err != nil {
			t.Fatal(err)
		}

		response := request(withPluginRevision(admin, view.Revision), "PUT", path+"/configuration", body(values+`,"token":"hidden"`))
		for _, result := range []*httptest.ResponseRecorder{response, request(admin, "GET", path, "")} {
			var detail struct {
				Revision string                     `json:"revision"`
				Settings map[string]json.RawMessage `json:"settings"`
			}
			if result.Code != http.StatusOK || json.Unmarshal(result.Body.Bytes(), &detail) != nil ||
				bytes.Contains(result.Body.Bytes(), []byte("hidden")) {
				t.Fatal("invalid plugin response", result.Code)
			}

			if !maps.EqualFunc(want, detail.Settings, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
				t.Fatalf("settings changed type or precision: got %s, want {%s}", detail.Settings, values)
			}

			view.Revision = detail.Revision
		}
	}
}

func TestPluginAPIProtectsSecretsAndRequiresExplicitApproval(t *testing.T) {
	var (
		deployment *service.ServerLifecycleService
		activity   *service.ActivityService
	)

	f := newAccessFixtureWithServices(t, true, func(d *service.ServerLifecycleService, a *service.ActivityService) {
		deployment, activity = d, a
	})
	state := t.TempDir()
	setup := service.NewPluginService(f.db.ORM(), state, deployment)
	t.Cleanup(setup.Close)
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithActivity(activity).WithPlugins(setup))

	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	const (
		base   = "/api/v1/plugins"
		path   = base + "/test.events"
		secret = "private-plugin-token"
	)

	data := pluginArchive(t, `{"schema":1,"id":"test.events","name":"Events","description":"Report power events","version":"1.0.0","author":"Example","api_version":1,"permissions":["events.power","http"],"actions":[{"id":"report","name":"Report","triggers":["manual","schedule"]}],"network":{"hosts":["events.example.com"]},"settings":[{"key":"token","type":"secret","required":true}]}`)

	req := httptest.NewRequestWithContext(t.Context(), "POST", base, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/zip")

	response = httptest.NewRecorder()
	admin.ServeHTTP(response, req)

	var view plugins.View
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &view) != nil || view.State != "installed" || view.Digest == "" {
		t.Fatal(response.Code, response.Body)
	}

	const suffix = "-雪-\uFFFD" + `-\uFFFD-\uD834\uDd1E-\\uD800`

	config := fmt.Sprintf(`{"settings":{"token":"%s%s"},"server_ids":[%q]}`, secret, suffix, server.ID)

	tag := `"` + view.Revision + `"`
	for _, tags := range [][]string{{""}, {`""`}, {"*"}, {view.Revision}, {"W/" + tag}, {tag + ", " + tag}, {tag, tag}} {
		invalid := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, value := range tags {
				r.Header.Add("If-Match", value)
			}

			admin.ServeHTTP(w, r)
		})
		expectAccess(t, invalid, "PUT", path+"/configuration", config, http.StatusBadRequest)
	}

	// A newly selected server can disappear without changing the plugin revision.
	input.Name, input.Ports[0].HostPort = "Retiring", 25566
	response = request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var retiring model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &retiring) != nil {
		t.Fatal(response.Code, response.Body)
	}

	if err := repository.NewServerRepository(f.db.ORM()).BeginDeletion(t.Context(), retiring.ID); err != nil {
		t.Fatal(err)
	}

	response = request(f.admin, "GET", "/api/v1/servers", "")

	var inventory []model.Server
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &inventory) != nil ||
		!slices.ContainsFunc(inventory, func(s model.Server) bool { return s.ID == retiring.ID && s.DeletionPending }) {
		t.Fatal("server inventory did not identify pending deletion", response.Code)
	}

	for _, id := range []string{retiring.ID, "missing"} {
		body := strings.Replace(config, server.ID, id, 1)
		response = request(withPluginRevision(admin, view.Revision), "PUT", path+"/configuration", body)

		var failure struct{ Code string }
		if response.Code != http.StatusBadRequest || json.Unmarshal(response.Body.Bytes(), &failure) != nil ||
			failure.Code != "plugin.scope_unavailable" || strings.Contains(response.Body.String(), secret) {
			t.Fatal("expected a safe, actionable scope error", response.Code, failure.Code)
		}
	}

	response = request(admin, "PUT", path+"/configuration", config)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), secret) || json.Unmarshal(response.Body.Bytes(), &view) != nil || !slices.Equal(view.ConfiguredSecrets, []string{"token"}) {
		t.Fatal("configuration should return only the name of the secret", response.Code)
	}

	reviewed := withPluginRevision(admin, view.Revision)
	expectAccess(t, reviewed, "PUT", path+"/configuration", strings.Replace(config, `"`+secret+suffix+`"`, "null", 1), http.StatusBadRequest)
	expectAccess(t, reviewed, "PUT", path+"/configuration", strings.Replace(config, `{`, `{"unknown":true,`, 1), http.StatusBadRequest)
	expectAccess(t, reviewed, "PUT", path+"/configuration", strings.Replace(config, `{`, `{"automatic":true,`, 1), http.StatusBadRequest)
	expectAccess(t, reviewed, "PUT", path+"/configuration", config+` {}`, http.StatusBadRequest)
	expectAccess(t, reviewed, "PUT", path+"/configuration", config+strings.Repeat(" ", 1<<20), http.StatusRequestEntityTooLarge)

	for _, malformed := range []string{"\xff", `\uD800`, `\udfff`, `\uD800\u0041`, `\uDC00\uD800`, `\uD800\\uDC00`} {
		body := strings.Replace(config, secret+suffix, "private-replacement"+malformed, 1)

		response = request(reviewed, "PUT", path+"/configuration", body)
		if response.Code != http.StatusBadRequest || strings.Contains(response.Body.String(), "private-") {
			t.Fatalf("unsafe response to malformed credential %q: status %d", malformed, response.Code)
		}
	}

	stored, err := repository.NewPluginRepository(f.db.ORM()).Get(t.Context(), view.Manifest.ID)
	if err != nil || stored.Generation != view.Revision {
		t.Fatal("rejected configuration changed the revision", err)
	}

	secrets := secretstore.Store{Directory: filepath.Join(state, "plugin-secrets")}
	if value, err := secrets.Get(stored.Secrets["token"]); err != nil || value != secret+"-雪-\uFFFD-\uFFFD-\U0001D11E-\\uD800" {
		t.Fatal("original Unicode credential was not preserved", err)
	}

	approval := fmt.Sprintf(`{"digest":%q,"permissions":["events.power","http"],"hosts":["events.example.com"]}`, view.Digest)

	expectAccess(t, reviewed, "POST", path+"/enable", `{"digest":"x","permissions":[]}`, http.StatusBadRequest)
	expectAccess(t, reviewed, "POST", path+"/enable", strings.Replace(approval, "events.example.com", "other.example.com", 1), http.StatusConflict)

	// Another administrator rotates only the credential; every visible
	// package, scope and permission field in the pending approval still matches.
	changed, err := setup.Configure(t.Context(), view.Manifest.ID, view.Revision, plugins.Config{
		Settings: plugins.Settings{"token": "replacement"}, ServerIDs: view.ServerIDs,
	})
	if err != nil {
		t.Fatal(err)
	}

	expectAccess(t, reviewed, "PUT", path+"/configuration", config, http.StatusPreconditionFailed)
	expectAccess(t, reviewed, "POST", path+"/enable", approval, http.StatusPreconditionFailed)
	expectAccess(t, reviewed, "DELETE", path, "", http.StatusPreconditionFailed)

	response = request(withPluginRevision(admin, changed.Revision), "POST", path+"/enable", approval)
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil || view.State != "enabled" {
		t.Fatal("fresh approval failed", response.Code)
	}

	enabled := withPluginRevision(admin, view.Revision)
	expectAccess(t, enabled, "DELETE", path, "", http.StatusConflict)

	options := base + "/actions/options?server_id="
	expectAccess(t, admin, "GET", base+"/actions/options", "", http.StatusBadRequest)
	response = request(admin, "GET", options+server.ID, "")

	var choices []repository.PluginActions
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &choices) != nil || len(choices) != 1 ||
		choices[0].PluginDigest != view.Digest || len(choices[0].Actions) != 1 || choices[0].Actions[0].ID != "report" ||
		strings.Contains(response.Body.String(), "token") || strings.Contains(response.Body.String(), "settings") {
		t.Fatal("missing action or private configuration in server choices", response.Code)
	}

	body := fmt.Sprintf(`{"server_id":%q}`, server.ID)
	expectAccess(t, enabled, "POST", path+"/actions/"+secret, body, http.StatusConflict)

	if event := assertAuditOutcome(t, f, "plugin.run", audit.Failed, "plugin:test.events"); event.Target != "plugin:test.events" {
		t.Fatal("rejected action retained unverified request details")
	}

	expectAccess(t, reviewed, "POST", path+"/actions/report", body, http.StatusPreconditionFailed)
	expectAccess(t, enabled, "POST", path+"/actions/report", `{"server_id":"unassigned"}`, http.StatusConflict)
	expectAccess(t, admin, "POST", path+"/actions/report", body, http.StatusAccepted)

	var queued database.PluginRun
	if err := f.db.ORM().Where("server_id = ?", server.ID).Take(&queued).Error; err != nil ||
		queued.Type != "manual.report" || queued.State != plugins.RunPending || queued.ActionUserID == 0 || queued.ScheduleRunID != "" {
		t.Fatal("manual action did not queue under the administrator", err)
	}

	store := repository.NewPluginRepository(f.db.ORM())

	work, _, err := store.Claim(t.Context())
	if err != nil || work == nil || work.ID != queued.ID {
		t.Fatal("could not claim manual action", err)
	}

	if err := store.BeforeSend(t.Context(), *work); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Finish(t.Context(), *work, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
		t.Fatal(err)
	}

	retry := fmt.Sprintf("%s/activity/%d/retry", path, queued.ID)
	expectAccess(t, enabled, "POST", retry, `{}`, http.StatusPreconditionFailed)
	expectAccess(t, admin, "POST", retry, `{}`, http.StatusNoContent)
	expectAccess(t, withPluginRevision(admin, work.Revision), "POST", retry, `{}`, http.StatusConflict)
	expectAccess(t, admin, "POST", retry, `{}`, http.StatusConflict)

	// A live edit preserves a concurrent delivery failure. The response must
	// contain the caller's translation, not the stored diagnostic key.
	const diagnostic = "plugin.execution_failed"

	if err := f.db.ORM().Model(&database.Plugin{}).Where("id = ?", view.Manifest.ID).Update("error", diagnostic).Error; err != nil {
		t.Fatal(err)
	}

	req = httptest.NewRequestWithContext(t.Context(), "PUT", path+"/configuration", strings.NewReader(config))
	req.Header.Set("Accept-Language", "pt-BR")
	req.Header.Set("Content-Type", "application/json")

	response = httptest.NewRecorder()
	enabled.ServeHTTP(response, req)

	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil ||
		view.Error == "" || view.Error != locale.For("pt-BR").Text(diagnostic) {
		t.Fatal("live edit returned an untranslated diagnostic", response.Code, view.Error)
	}

	response = request(admin, "GET", base, "")

	var summaries []plugins.Summary
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &summaries) != nil || len(summaries) != 1 {
		t.Fatal("invalid plugin inventory", response.Code)
	}

	summary := summaries[0]
	if summary.ID != view.Manifest.ID || summary.Name != view.Manifest.Name || summary.Version != view.Manifest.Version ||
		summary.State != view.State || summary.Revision != view.Revision || summary.ServerCount != 1 || summary.Error != locale.For(locale.English).Text(diagnostic) {
		t.Fatal("inventory did not reflect the live installation", summary)
	}

	for _, key := range []string{"manifest", "previous_manifest", "settings", "server_ids", "configured_secrets", "digest"} {
		if strings.Contains(response.Body.String(), `"`+key+`":`) {
			t.Fatalf("inventory returned detail field %q", key)
		}
	}

	response = request(admin, "GET", path, "")

	var detail plugins.View
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &detail) != nil ||
		detail.Revision != summary.Revision ||
		!slices.Equal(detail.ServerIDs, view.ServerIDs) || !slices.Equal(detail.ConfiguredSecrets, []string{"token"}) || strings.Contains(response.Body.String(), secret) {
		t.Fatal("detail did not preserve the reviewed configuration safely", response.Code)
	}

	response = request(withPluginRevision(admin, view.Revision), "POST", path+"/disable", `{}`)
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil || view.State != "disabled" {
		t.Fatal("disable failed", response.Code)
	}

	if err := os.Remove(filepath.Join(state, "plugins", view.Manifest.ID, view.Digest, "plugin.wasm")); err != nil {
		t.Fatal(err)
	}

	disabled := withPluginRevision(admin, view.Revision)

	response = request(disabled, "POST", path+"/enable", approval)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "plugin.module_unavailable") || strings.Contains(response.Body.String(), state) {
		t.Fatal("missing module diagnostic", response.Code, response.Body)
	}

	expectAccess(t, disabled, "DELETE", path, "", http.StatusNoContent)

	var targets []string
	if err := f.db.ORM().Model(&database.AuditEvent{}).Where("action = ? AND outcome = ?", "plugin.configure", audit.Succeeded).Pluck("target", &targets).Error; err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(targets, []string{"plugin:test.events", "plugin:test.events"}) {
		t.Fatal("expected only the plugin ID for both configuration saves")
	}

	runID, ok := strings.CutPrefix(queued.EventID, "action:")
	if !ok || runID == "" {
		t.Fatal("missing manual invocation ID", queued.EventID)
	}

	target := "plugin:test.events action:report server:" + server.ID + " run:" + runID

	event := assertAuditOutcome(t, f, "plugin.run", audit.Accepted, target)
	if event.Target != target || event.UserID == nil || *event.UserID != queued.ActionUserID {
		t.Fatal("audit record did not identify the queued invocation and its administrator")
	}

	for _, action := range []audit.Action{"plugin.install", "plugin.enable", "plugin.disable", "plugin.remove"} {
		if event := assertAuditOutcome(t, f, action, audit.Succeeded, "plugin:test.events"); event.Target != "plugin:test.events" {
			t.Fatalf("%s retained more than the plugin ID", action)
		}
	}
}

type pluginUploadRecorder struct {
	*httptest.ResponseRecorder
	readDeadline, writeDeadline time.Time
}

func (w *pluginUploadRecorder) SetReadDeadline(deadline time.Time) error {
	w.readDeadline = deadline
	return nil
}

func (w *pluginUploadRecorder) SetWriteDeadline(deadline time.Time) error {
	w.writeDeadline = deadline
	return nil
}

func TestPluginUploadDeadlines(t *testing.T) {
	f := newAccessFixture(t)
	setup := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
	t.Cleanup(setup.Close)
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithPlugins(setup))

	const base = "/api/v1/plugins"
	for _, route := range []struct{ method, path string }{
		{"POST", base + "/preview"},
		{"POST", base},
		{"PUT", base + "/test.events/package"},
	} {
		t.Run(route.path, func(t *testing.T) {
			body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(fmt.Errorf("private-upload-data: %w", os.ErrDeadlineExceeded)))
			req := httptest.NewRequestWithContext(t.Context(), route.method, route.path, body)
			req.Header.Set("Accept-Language", "pt-BR")

			w := &pluginUploadRecorder{ResponseRecorder: httptest.NewRecorder()}
			start := time.Now()

			withPluginRevision(admin, "reviewed").ServeHTTP(w, req)

			if w.readDeadline.Before(start.Add(2*time.Minute)) || w.readDeadline.After(time.Now().Add(2*time.Minute)) ||
				!w.writeDeadline.After(w.readDeadline) || !w.writeDeadline.Before(w.readDeadline.Add(time.Minute)) {
				t.Fatal("upload deadlines", start, w.readDeadline, w.writeDeadline)
			}

			var response struct{ Code, Error string }
			if w.Code != http.StatusRequestTimeout || json.Unmarshal(w.Body.Bytes(), &response) != nil ||
				response.Code != "plugin.upload_timeout" || response.Error == "" || w.Header().Get("Content-Language") != "pt-BR" ||
				strings.Contains(w.Body.String(), "private-upload-data") {
				t.Fatal(w.Code, w.Body, w.Header())
			}
		})
	}
}

func TestPluginUploadCapacityIncludesPendingBodies(t *testing.T) {
	f := newAccessFixture(t)
	setup := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithPlugins(setup))

	const base = "/api/v1/plugins"

	// Pipe writes return only once the handler has started reading. Leave
	// both bodies open while the third request competes for admission.
	var uploads [2]*io.PipeWriter

	done := make(chan int, len(uploads))

	for i, path := range []string{base, base + "/preview"} {
		body, upload := io.Pipe()
		uploads[i] = upload

		t.Cleanup(func() { _ = upload.Close() })

		req := httptest.NewRequestWithContext(t.Context(), "POST", path, body)

		go func() {
			w := httptest.NewRecorder()
			admin.ServeHTTP(w, req)

			_ = body.Close()

			done <- w.Code
		}()

		if _, err := upload.Write([]byte("partial")); err != nil {
			t.Fatal(err)
		}
	}

	body := strings.NewReader("unread")
	req := httptest.NewRequestWithContext(t.Context(), "PUT", base+"/test.events/package", body)
	w := &pluginUploadRecorder{ResponseRecorder: httptest.NewRecorder()}
	withPluginRevision(admin, "reviewed").ServeHTTP(w, req)

	if !w.readDeadline.IsZero() || !w.writeDeadline.IsZero() {
		t.Fatal("rejected upload extended deadlines", w.readDeadline, w.writeDeadline)
	}

	if w.Code != http.StatusServiceUnavailable || body.Len() != len("unread") {
		t.Fatal("replacement upload read despite full capacity", w.Code, body.Len())
	}

	for _, upload := range uploads {
		if err := upload.Close(); err != nil {
			t.Fatal(err)
		}

		if status := <-done; status != http.StatusBadRequest {
			t.Fatal("partial archive status", status)
		}
	}

	expectAccess(t, admin, "POST", base+"/preview", "invalid", http.StatusBadRequest)
}

func TestPluginRequestBoundaries(t *testing.T) {
	f := newAccessFixture(t)
	setup := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
	t.Cleanup(setup.Close)
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithPlugins(setup))

	const path = "/api/v1/plugins/test.events/activity"
	expectAccess(t, admin, "GET", path+"?page_size=101", "", http.StatusBadRequest)

	attempt := withPluginRevision(admin, "reviewed")
	for _, run := range []string{"0", "01", "+1", "9223372036854775808"} {
		expectAccess(t, attempt, "POST", path+"/"+run+"/retry", `{}`, http.StatusBadRequest)
	}

	expectAccess(t, attempt, "POST", path+"/1/retry", `{}`, http.StatusNotFound)

	for _, tc := range []struct {
		reader io.Reader
		length int64
		status int
		code   string
	}{
		{strings.NewReader("private-upload-data"), -1, http.StatusBadRequest, "plugin.invalid"},
		{iotest.ErrReader(io.ErrUnexpectedEOF), -1, http.StatusBadRequest, "plugin.invalid"},
		{iotest.ErrReader(os.ErrDeadlineExceeded), plugins.MaxPackageBytes + 1, http.StatusRequestEntityTooLarge, "plugin.too_large"},
		{iotest.ErrReader(&http.MaxBytesError{Limit: plugins.MaxPackageBytes}), -1, http.StatusRequestEntityTooLarge, "plugin.too_large"},
	} {
		req := httptest.NewRequestWithContext(t.Context(), "POST", "/api/v1/plugins/preview", tc.reader)
		req.Header.Set("Accept-Language", "pt-BR")
		req.ContentLength = tc.length
		w := httptest.NewRecorder()
		admin.ServeHTTP(w, req)

		var body struct{ Code, Error string }
		if w.Code != tc.status || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code != tc.code || body.Error == "" || w.Header().Get("Content-Language") != "pt-BR" || strings.Contains(w.Body.String(), "private-upload-data") {
			t.Fatal(w.Code, w.Body, w.Header())
		}
	}
}
