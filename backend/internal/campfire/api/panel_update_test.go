package api_test

import (
	"net/http"
	"strings"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
)

func TestPanelUpdateStatusAccess(t *testing.T) {
	const path = "/api/v1/panel/update-status"

	f := newAccessFixture(t)
	user, browser := f.user("panel-reader", database.UserRole)
	expectAccess(t, f.panel, "GET", path, "", http.StatusUnauthorized)
	expectAccess(t, browser, "GET", path, "", http.StatusForbidden)

	_, preview := previewAs(t, f.admin, user.ID)
	expectAccess(t, preview, "GET", path, "", http.StatusForbidden)

	_, scoped := createTestAPIToken(t, f.admin, `["sparks.manage"]`)
	expectAccess(t, bearerAPI(f.panel, scoped), "GET", path, "", http.StatusForbidden)

	_, unrestricted := createTestAPIToken(t, f.admin, `["*"]`)
	expectAccess(t, bearerAPI(f.panel, unrestricted), "GET", path, "", http.StatusOK)

	response := request(f.admin, "GET", path, "")
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "{}" {
		t.Fatalf("admin status before first check: %d %s", response.Code, response.Body)
	}

	version := "v1.2.3"
	admin := authenticatedTestAPI(t, f.db, api.New(nil, nil, nil).WithPanelUpdates(func() string { return version }))

	response = request(admin, "GET", path, "")
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"available_version":"v1.2.3"}` {
		t.Fatalf("cached update missing: %d %s", response.Code, response.Body)
	}

	version = ""

	response = request(admin, "GET", path, "")
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "{}" {
		t.Fatalf("stale update notice: %d %s", response.Code, response.Body)
	}
}
