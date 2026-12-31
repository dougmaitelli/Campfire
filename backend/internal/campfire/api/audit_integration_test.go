package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"
)

func assertAuditOutcome(t *testing.T, f *accessFixture, action audit.Action, outcome audit.Outcome, target string) database.AuditEvent {
	t.Helper()

	var rows []database.AuditEvent
	if err := f.db.ORM().Where("action = ? AND outcome = ?", action, outcome).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}

	if len(rows) != 1 || !strings.HasPrefix(rows[0].Target, target) {
		t.Fatalf("expected one %s/%s on %s; got %+v", action, outcome, target, rows)
	}

	return rows[0]
}

func TestAuditActionFiltersAreExact(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	user, member := f.seededRegularUser(t, "audit-reader")
	now := time.Now().Unix()

	rows := []database.AuditEvent{
		{ID: "old", UserID: &user.ID, Action: "plugin.check_update", Target: "plugin:my-tool", Outcome: audit.Succeeded, CreatedAt: now - 1},
		{ID: "new", Action: "plugin.check_update", Target: "plugin:my-tool", Outcome: audit.Succeeded, CreatedAt: now},
		{ID: "other", Action: "plugin.check_update", Target: "plugin:my_tool", Outcome: audit.Succeeded, CreatedAt: now},
		{ID: "custom", UserID: &user.ID, Action: "plugin.my-action", Target: "plugin:my-tool", Outcome: audit.Succeeded, CreatedAt: now},
	}
	if err := f.db.ORM().Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	for i, id := range []string{"new", "old"} {
		path := fmt.Sprintf("/api/v1/audit?action=plugin.check_update&target=plugin:my-tool&page_size=1&page=%d", i+1)
		response := request(f.admin, "GET", path, "")

		var page pagination.Page[database.AuditEvent]
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil ||
			page.Pagination.TotalItems != 2 || len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].Action != "plugin.check_update" {
			t.Fatal(path, response.Code, response.Body)
		}
	}

	response := request(f.admin, "GET", "/api/v1/audit?action=plugin.check-update", "")

	var page pagination.Page[database.AuditEvent]
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Pagination.TotalItems != 0 || len(page.Items) != 0 {
		t.Fatal("non-matching action returned events", response.Code, response.Body)
	}

	response = request(member, "GET", "/api/v1/auth/profile/history", "")

	var items []database.AuditEvent
	if response.Code != http.StatusOK || unmarshalPageItems(response.Body.Bytes(), &items) != nil ||
		len(items) != 2 || items[0].Action != "plugin.my-action" || items[1].Action != "plugin.check_update" || items[1].Target != "plugin:my-tool" {
		t.Fatal("personal history changed an action or target", response.Code, response.Body)
	}
}

func TestForcedSparkUpdateAuditAction(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	expectAccess(t, f.admin, "POST", "/api/v1/sparks/test-spark/update", `{"force":true}`, http.StatusServiceUnavailable)
	assertAuditOutcome(t, f, "spark.force_update", audit.Failed, "spark:test-spark")
}

func TestAuditServerFilterIncludesPluginOperations(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)

	rows := []database.AuditEvent{
		{ID: "operation", Target: "server:game", Action: "server.restart", Username: "approver", PluginID: "maintenance", OperationID: "run-1", Outcome: audit.Succeeded, CreatedAt: 3},
		{ID: "request", Target: "server:game", Action: "server.restart", APITokenID: 7, Status: http.StatusAccepted, Outcome: audit.Accepted, CreatedAt: 2},
		{ID: "other", Target: "server:game2", Action: "server.restart", Outcome: audit.Succeeded, CreatedAt: 1},
	}
	if err := f.db.ORM().Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	response := request(f.admin, "GET", "/api/v1/audit?target=server:game", "")
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body)
	}

	var items []map[string]json.RawMessage
	if err := unmarshalPageItems(response.Body.Bytes(), &items); err != nil || len(items) != 2 {
		t.Fatal("expected only exact server matches", response.Body, err)
	}

	operation, ordinary := items[0], items[1]
	if string(operation["plugin_id"]) != `"maintenance"` || string(operation["operation_id"]) != `"run-1"` ||
		string(operation["username"]) != `"approver"` || string(operation["target"]) != `"server:game"` {
		t.Fatal("missing plugin attribution", response.Body)
	}

	if ordinary["plugin_id"] != nil || ordinary["operation_id"] != nil ||
		string(ordinary["api_token_id"]) != "7" || string(ordinary["status"]) != "202" {
		t.Fatal("unexpected request metadata", response.Body)
	}
}

func TestAuditLogicalFileActionsAndSensitiveMetadata(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	member, _ := f.user("audit-member", database.UserRole)
	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	endpoint := "/api/v1/servers/" + server.ID

	for _, operation := range []model.FileOperation{model.FileOperationUploadChunk, model.FileOperationStat, model.FileOperationList, model.FileOperationCompressStatus, model.FileOperationExtractStatus} {
		for range 3 {
			expectAccess(t, f.admin, "POST", endpoint+"/files", fmt.Sprintf(`{"operation":%q,"path":"world.dat"}`, operation), http.StatusOK)
		}
	}

	var noise int64
	if err := f.db.ORM().Model(&database.AuditEvent{}).Where("action LIKE ? OR action = ?", "server.files.%", "server.files").Count(&noise).Error; err != nil || noise != 0 {
		t.Fatal("routine file requests generated audit noise", noise, err)
	}

	// Raw API chunk reads do not have an enclosing audited download; keep
	// them visible so clients cannot bypass auditing by choosing this endpoint.
	expectAccess(t, f.admin, "POST", endpoint+"/files", `{"operation":"read.chunk","path":"world.dat","revision":"metadata"}`, http.StatusOK)
	assertAuditOutcome(t, f, "server.files.read.chunk", audit.Succeeded, "server:"+server.ID)
	expectAccess(t, f.admin, "POST", endpoint+"/files", `{"operation":"upload.commit","path":"world.dat"}`, http.StatusOK)
	assertAuditOutcome(t, f, "server.files.upload.commit", audit.Succeeded, "server:"+server.ID)
	f.runtime.files = func(model.FileRequest) (model.FileResult, error) {
		return model.FileResult{}, &model.FileError{Code: model.FileConflict, Message: "private failure payload"}
	}
	expectAccess(t, f.admin, "POST", endpoint+"/files", `{"operation":"upload.chunk","path":"world.dat"}`, http.StatusConflict)
	assertAuditOutcome(t, f, "server.files.upload.chunk", audit.Failed, "server:"+server.ID)
	expectAccess(t, f.admin, "POST", endpoint+"/files", `{"operation":"private-operation-input"}`, http.StatusBadRequest)
	assertAuditOutcome(t, f, "server.files.invalid", audit.Failed, "server:"+server.ID)
	expectAccess(t, f.admin, "POST", endpoint+"/console", `{"command":"private-console-command"}`, http.StatusOK)
	assertAuditOutcome(t, f, "server.command", audit.Succeeded, "server:"+server.ID)
	expectAccess(t, f.admin, "POST", endpoint+"/access/grants", fmt.Sprintf(`{"username":"audit-member","access_role_id":%d}`, database.OperatorRole), http.StatusNoContent)

	grant := assertAuditOutcome(t, f, "server.access.grant", audit.Succeeded, "server:"+server.ID)
	if !strings.Contains(grant.Target, "username:audit-member") || !strings.Contains(grant.Target, "access_role:") {
		t.Fatal("missing grant subject", grant.Target)
	}

	expectAccess(t, f.admin, "PUT", endpoint+"/owner", fmt.Sprintf(`{"user_id":%d}`, member.ID), http.StatusOK)

	owner := assertAuditOutcome(t, f, "server.owner.transfer", audit.Succeeded, "server:"+server.ID)
	if !strings.Contains(owner.Target, fmt.Sprintf("user:%d", member.ID)) {
		t.Fatal("missing owner", owner.Target)
	}

	var rows []database.AuditEvent
	if err := f.db.ORM().Find(&rows).Error; err != nil {
		t.Fatal(err)
	}

	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}

	for _, secret := range []string{"private-console-command", "private failure payload", "private-operation-input"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("audit retained content")
		}
	}
}
