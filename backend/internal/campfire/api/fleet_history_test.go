package api_test

import (
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPersonalHistoryIsScopedBoundedAndBrowserOnly(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	me, browser := f.user("history-self", database.UserRole)
	other, _ := f.user("history-other", database.UserRole)

	now := time.Now().Unix()
	for i := range 52 {
		row := database.AuditEvent{ID: fmt.Sprintf("own-%02d", i), UserID: &me.ID, Action: "server.start", CreatedAt: now + int64(i), Outcome: audit.Succeeded}
		if i == 51 {
			row.Target = "server:game"
			row.PluginID = "maintenance"
			row.OperationID = "run-1"
		}

		if err := f.db.ORM().Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, id := range []*int64{nil, &other.ID} {
		row := database.AuditEvent{
			ID: fmt.Sprint("excluded-", id), UserID: id, Username: me.Username,
			Action: "other.private", PluginID: "private-plugin", OperationID: "private-run", CreatedAt: now + 1000,
		}
		if err := f.db.ORM().Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	const endpoint = "/api/v1/auth/profile/history"

	resp := request(browser, "GET", fmt.Sprintf("%s?user_id=%d", endpoint, other.ID), "")

	var result struct {
		Items []repository.PersonalAction `json:"items"`
	}
	if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &result) != nil || len(result.Items) != 50 || result.Items[0].ID != "own-51" || strings.Contains(resp.Body.String(), "other.private") {
		t.Fatal(resp.Code, resp.Body)
	}

	first := result.Items[0]
	if first.Target != "server:game" || first.PluginID != "maintenance" || first.OperationID != "run-1" {
		t.Fatalf("missing personal operation attribution: %+v", first)
	}

	body := resp.Body.String()
	if strings.Count(body, `"plugin_id":`) != 1 || strings.Count(body, `"operation_id":`) != 1 || strings.Contains(body, "private-") {
		t.Fatalf("unexpected attribution in personal history: %s", body)
	}

	_, preview := previewAs(t, f.admin, me.ID)
	expectAccess(t, preview, "GET", endpoint, "", http.StatusForbidden)
	_, secret := createTestAPIToken(t, browser, `["*"]`)
	expectAccess(t, bearerAPI(f.panel, secret), "GET", endpoint, "", http.StatusForbidden)
	expectAccess(t, f.panel, "GET", endpoint, "", http.StatusUnauthorized)
}
func TestDiagnosticsAccessAndUnsupportedResponse(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	_, member := f.user("not-spark-manager", database.UserRole)
	spark, _, _ := serverFixture(t, f.admin)

	expectAccess(t, member, "GET", "/api/v1/sparks/"+spark.ID+"/logs/stream", "", http.StatusForbidden)
	endpoint := "/api/v1/sparks/" + spark.ID + "/diagnostics"
	expectAccess(t, member, "GET", endpoint, "", http.StatusForbidden)
	reply := request(f.admin, "GET", endpoint, "")

	var d struct {
		Status string `json:"status"`
	}
	if reply.Code != 200 || json.Unmarshal(reply.Body.Bytes(), &d) != nil || d.Status != "unsupported" || strings.Contains(reply.Body.String(), `"backup_outcomes":`) || strings.Contains(reply.Body.String(), `"live":`) {
		t.Fatal(reply.Code, reply.Body)
	}

	expectAccess(t, f.admin, "GET", "/api/v1/sparks/not-found/diagnostics", "", http.StatusNotFound)
}
