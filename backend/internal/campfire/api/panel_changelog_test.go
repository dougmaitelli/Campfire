package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/buildinfo"
)

func TestPanelChangelogFirstAdministrator(t *testing.T) {
	const (
		path      = "/api/v1/panel/changelog"
		installed = `{"version":"v1.0.0","tab":"a"}`
		upgraded  = `{"version":"v1.1.0","tab":"a"}`
	)

	original := buildinfo.Version

	t.Cleanup(func() { buildinfo.Version = original })

	buildinfo.Version = "v1.0.0"
	f := newAccessFixture(t)
	expectAccess(t, f.admin, "POST", path, installed, http.StatusNoContent)
	expectAccess(t, f.admin, "POST", path, upgraded, http.StatusNoContent)

	buildinfo.Version = "dev"

	expectAccess(t, f.admin, "POST", path, `{"version":"dev","tab":"a"}`, http.StatusNoContent)

	buildinfo.Version = "v1.1.0"
	user, viewer := f.user("reader", database.UserRole)
	_, other := f.user("another-admin", database.AdminRole)
	_, preview := previewAs(t, f.admin, user.ID)
	_, token := createTestAPIToken(t, f.admin, `["*"]`)
	expectAccess(t, f.panel, "POST", path, upgraded, http.StatusUnauthorized)
	expectAccess(t, viewer, "POST", path, upgraded, http.StatusForbidden)
	expectAccess(t, preview, "POST", path, upgraded, http.StatusForbidden)
	expectAccess(t, bearerAPI(f.panel, token), "POST", path, upgraded, http.StatusForbidden)
	expectAccess(t, other, "POST", path, upgraded, http.StatusNoContent)
	expectAccess(t, f.admin, "POST", path, installed, http.StatusNoContent)
	expectAccess(t, f.admin, "POST", path, `{"version":"v1.1.0"}`, http.StatusBadRequest)
	expectAccess(t, f.admin, "GET", "/api/v1/panel/update-status", "", http.StatusOK)

	response := request(f.admin, "POST", path, upgraded)

	var notes service.PanelChangelog
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &notes) != nil || notes.Version != "v1.1.0" {
		t.Fatalf("missing installed release: %d %s", response.Code, response.Body)
	}

	expectAccess(t, preview, "PUT", path, upgraded, http.StatusForbidden)
	expectAccess(t, bearerAPI(f.panel, token), "PUT", path, upgraded, http.StatusForbidden)
	expectAccess(t, viewer, "PUT", path, upgraded, http.StatusForbidden)
	expectAccess(t, other, "PUT", path, upgraded, http.StatusNoContent)
	expectAccess(t, f.admin, "PUT", path, installed, http.StatusNoContent)
	expectAccess(t, f.admin, "PUT", path, `{"version":"v1.1.0","tab":"b"}`, http.StatusNoContent)
	expectAccess(t, f.admin, "POST", path, upgraded, http.StatusOK)
	expectAccess(t, f.admin, "PUT", path, upgraded, http.StatusNoContent)
	expectAccess(t, f.admin, "PUT", path, upgraded, http.StatusNoContent)
	expectAccess(t, f.admin, "POST", path, upgraded, http.StatusNoContent)

	if err := f.db.ORM().Model(&database.User{}).Where("id = ?", 1).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}

	expectAccess(t, other, "POST", path, upgraded, http.StatusNoContent)

	buildinfo.Version = "v1.2.0"

	expectAccess(t, other, "POST", path, `{"version":"v1.2.0","tab":"b"}`, http.StatusOK)
}
