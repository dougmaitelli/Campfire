package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

func TestPluginPagesRespectViewerAssignmentAndRevision(t *testing.T) {
	var deployment *service.ServerLifecycleService

	f := newAccessFixtureWithServices(t, true, func(d *service.ServerLifecycleService, _ *service.ActivityService) { deployment = d })
	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	ctx := t.Context()
	setup := service.NewPluginService(f.db.ORM(), t.TempDir(), deployment)
	t.Cleanup(setup.Close)
	panel := api.New(nil, nil, nil).WithPlugins(setup)
	admin := authenticatedTestAPI(t, f.db, panel)
	f.panel = panel.Handler()
	user, member := f.user("page-reader", database.UserRole)
	_, preview := previewAs(t, admin, user.ID)
	_, token := createTestAPIToken(t, member, `["*"]`)

	data := pluginArchiveWithAssets(t, `{"schema":1,"id":"test.pages","name":"Reports","version":"1.0.0","api_version":1,
		"permissions":["ui.pages","servers.read","servers.settings"],"settings":[{"key":"token","type":"secret"}],
		"actions":[{"id":"report","name":"Report","triggers":["schedule"]}],
		"pages":[{"id":"news","name":"News","location":"sidebar","entry":"ui/news.html"},
		{"id":"stats","name":"Stats","location":"server","entry":"ui/stats.html"}]}`, map[string]string{
		"ui/news.html": "<h1>Community news</h1>", "ui/stats.html": "<h1>Current server</h1>",
	})

	item, err := setup.Install(ctx, data)
	if err != nil {
		t.Fatal(err)
	}

	const (
		sidebar = "/api/v1/plugin-pages"
		news    = sidebar + "/test.pages/news"
	)

	base := "/api/v1/servers/" + server.ID
	tabs := base + "/plugins/pages"
	stats := base + "/plugins/test.pages/pages/stats"
	contextURL := stats + "/context"
	checkPages := func(handler http.Handler, path, expected string) {
		t.Helper()

		response := request(handler, "GET", path, "")

		var pages []repository.PluginPage
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &pages) != nil || pages == nil {
			t.Fatal(path, response.Code, response.Body)
		}

		if expected == "" && len(pages) != 0 || expected != "" && (len(pages) != 1 || pages[0].ID != expected || pages[0].Revision != item.Revision) {
			t.Fatal(path, pages)
		}

		if strings.Contains(response.Body.String(), "ui/") || strings.Contains(response.Body.String(), "token") {
			t.Fatal("discovery exposed installation data")
		}
	}
	checkPages(member, sidebar, "")
	expectAccess(t, withPluginRevision(admin, item.Revision), "GET", news, "", http.StatusNotFound)

	approval := plugins.Approval{Digest: item.Digest, Permissions: []string{"servers.read", "servers.settings"}}
	if _, err := setup.Enable(ctx, item.Manifest.ID, item.Revision, approval); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("enabled browser code without approving ui.pages", err)
	}

	approval.Permissions = item.Manifest.Permissions

	item, err = setup.Enable(ctx, item.Manifest.ID, item.Revision, approval)
	if err != nil {
		t.Fatal(err)
	}

	checkPages(member, sidebar, "news")
	checkPages(admin, tabs, "")
	expectAccess(t, member, "GET", news, "", http.StatusNotFound)
	expectAccess(t, member, "GET", tabs, "", http.StatusNotFound)
	expectAccess(t, withPluginRevision(admin, item.Revision), "GET", stats, "", http.StatusNotFound)

	stale := withPluginRevision(member, item.Revision)
	response = request(stale, "GET", news, "")

	var document struct {
		HTML string `json:"html"`
	}
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" ||
		response.Header().Get("Content-Type") != "application/json" || response.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(response.Header().Get("Content-Security-Policy"), "sandbox") || json.Unmarshal(response.Body.Bytes(), &document) != nil ||
		!strings.Contains(document.HTML, "Community news") || strings.Contains(document.HTML, "Current server") {
		t.Fatal("expected only the approved sidebar document as inert JSON", response.Code, response.Body)
	}

	response = request(f.admin, "POST", "/api/v1/roles", `{"name":"Reader","scope":"server","permissions":["server.view"]}`)

	var role service.RoleView
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &role) != nil {
		t.Fatal(response.Code, response.Body)
	}

	expectAccess(t, f.admin, "POST", base+"/access/grants", fmt.Sprintf(`{"username":%q,"access_role_id":%d}`, user.Username, role.ID), http.StatusNoContent)

	item, err = setup.Configure(ctx, item.Manifest.ID, item.Revision, plugins.Config{Digest: item.Digest, ServerIDs: []string{server.ID}, Settings: map[string]string{"token": "private-setting"}})
	if err != nil {
		t.Fatal(err)
	}

	checkPages(member, tabs, "stats")
	expectAccess(t, stale, "GET", news, "", http.StatusNotFound)
	expectAccess(t, stale, "GET", contextURL, "", http.StatusNotFound)

	for _, handler := range []http.Handler{preview, bearerAPI(f.panel, token)} {
		for _, path := range []string{sidebar, news, tabs, stats, contextURL} {
			expectAccess(t, withPluginRevision(handler, item.Revision), "GET", path, "", http.StatusForbidden)
		}
	}

	viewer := withPluginRevision(member, item.Revision)
	expectAccess(t, viewer, "GET", sidebar+"/test.pages/stats", "", http.StatusNotFound)
	expectAccess(t, viewer, "GET", base+"/plugins/test.pages/pages/news", "", http.StatusNotFound)
	expectAccess(t, viewer, "GET", stats, "", http.StatusOK)
	expectAccess(t, viewer, "GET", base+"/plugins/actions", "", http.StatusForbidden)
	response = request(viewer, "GET", contextURL, "")

	var info service.PageServerInfo

	decoder := json.NewDecoder(response.Body)
	decoder.DisallowUnknownFields()

	if response.Code != http.StatusOK || decoder.Decode(&info) != nil || info.ID != server.ID || info.Name != server.Name || info.Metrics != nil || info.GameState != nil {
		t.Fatal("unexpected viewer projection", response.Code, info)
	}

	item, err = setup.Configure(ctx, item.Manifest.ID, item.Revision, plugins.Config{Digest: item.Digest, Settings: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}

	checkPages(member, tabs, "")
	expectAccess(t, viewer, "GET", contextURL, "", http.StatusNotFound)
	expectAccess(t, withPluginRevision(member, item.Revision), "GET", stats, "", http.StatusNotFound)
	checkPages(member, sidebar, "news")

	if _, err := setup.Disable(ctx, item.Manifest.ID, item.Revision); err != nil {
		t.Fatal(err)
	}

	checkPages(member, sidebar, "")
	expectAccess(t, withPluginRevision(member, item.Revision), "GET", news, "", http.StatusNotFound)
}
