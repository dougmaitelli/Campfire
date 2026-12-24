package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpTransport struct {
	base         http.RoundTripper
	secret       string
	capabilities []string
}

func (m mcpTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.Header.Set("Authorization", "Bearer "+m.secret)

	if len(m.capabilities) > 0 {
		req.Header.Set("Campfire-MCP-Capabilities", strings.Join(m.capabilities, ", "))
	}

	return m.base.RoundTrip(req)
}

func TestHTTPPanelRestrictsMCPToLocalDevelopment(t *testing.T) {
	f := newAccessFixture(t)
	token, secret := createTestAPIToken(t, f.admin, `["*"]`)

	const body = `{"jsonrpc":"2.0","method":"tools/list","id":1}`

	for _, origin := range []string{"http://192.168.1.50:8080", "http://[fd00::1]:8080"} {
		panel := api.New(nil, nil, nil).WithAuthentication(f.auth, testOrigin(t, origin)).Handler()
		for _, client := range []http.Handler{panel, bearerAPI(panel, "invalid"), bearerAPI(panel, secret)} {
			response := request(client, "POST", "/mcp", body)
			if response.Code != http.StatusNotFound || response.Header().Get("WWW-Authenticate") != "" {
				t.Fatalf("%s: disabled MCP returned %d or requested credentials", origin, response.Code)
			}
		}
	}

	var saved database.APIToken
	if err := f.db.ORM().First(&saved, token.ID).Error; err != nil {
		t.Fatal(err)
	}

	if saved.LastUsedAt != token.LastUsedAt {
		t.Fatal("disabled MCP recorded token use")
	}

	for _, origin := range []string{"http://127.0.0.1:8080", "http://localhost:8080", "http://[::1]:8080", "https://panel.example.com"} {
		panel := api.New(nil, nil, nil).WithAuthentication(f.auth, testOrigin(t, origin)).Handler()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, origin+"/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")

		response := httptest.NewRecorder()
		bearerAPI(panel, secret).ServeHTTP(response, req)

		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"list_servers"`) {
			t.Fatalf("%s: expected MCP tools, got %d: %s", origin, response.Code, response.Body)
		}
	}
}

func TestMCPRequiresAPITokenAndSameOrigin(t *testing.T) {
	f := newAccessFixture(t)
	_, secret := createTestAPIToken(t, f.admin, `["*"]`)

	const body = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	// Even a valid browser session and CSRF token must not authenticate MCP.
	expectAccess(t, f.admin, "POST", "/mcp", body, http.StatusUnauthorized)
	expectAccess(t, f.panel, "POST", "/mcp?access_token="+secret, body, http.StatusUnauthorized)
	expectAccess(t, bearerAPI(f.panel, secret), "GET", "/mcp", "", http.StatusMethodNotAllowed)

	for _, tc := range []struct {
		header, value string
		status        int
	}{
		{"Origin", "https://other.example", http.StatusForbidden},
		{"Origin", "http://example.com", http.StatusForbidden},
		{"Sec-Fetch-Site", "cross-site", http.StatusForbidden},
		{"Campfire-MCP-Capabilities", "power, unknown", http.StatusBadRequest},
		{"Accept", "application/json", http.StatusBadRequest},
		{"Content-Type", "text/plain", http.StatusUnsupportedMediaType},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set(tc.header, tc.value)

		if tc.header == "Origin" && tc.value == "http://example.com" {
			req.Header.Add("Origin", "https://other.example")
		}

		rec := httptest.NewRecorder()
		bearerAPI(f.panel, secret).ServeHTTP(rec, req)

		if rec.Code != tc.status {
			t.Errorf("%s: got %d, want %d", tc.header, rec.Code, tc.status)
		}
	}
}

func TestMCPStreamablePanelAccess(t *testing.T) {
	const (
		privateLine = "connection refused: private-host.internal"
		privatePath = "config/private-runtime.ini"
	)

	f := newAccessFixtureWithServices(t, true, func(deployment *service.ServerLifecycleService, activity *service.ActivityService) {
		deployment.Activity = activity
	})
	operator, browser := f.user("operator", database.UserRole)
	_, other := f.user("outsider", database.UserRole)
	spark, ember, config := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, config))

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil || response.Code != http.StatusCreated {
		t.Fatal("could not create server", response.Code, err)
	}

	expectAccess(t, f.admin, "POST", "/api/v1/servers/"+server.ID+"/configuration", `{}`, http.StatusOK)
	members := "/api/v1/servers/" + server.ID + "/members"
	expectAccess(t, f.admin, "POST", members, `{"username":"operator","role_id":5}`, http.StatusOK)

	message := database.Notification{Kind: "alert", TargetType: "server", TargetID: server.ID, Severity: "warning", Title: "Private maintenance notice", CreatedAt: 1}
	if err := repository.NewNotificationRepository(f.db.ORM()).Emit(t.Context(), &message, false); err != nil {
		t.Fatal(err)
	}

	var (
		current          atomic.Pointer[model.RuntimeStatus]
		stoppedInstaller atomic.Bool
	)

	f.runtime.execute = func(_ context.Context, req model.RuntimeRequest) (model.RuntimeStatus, error) {
		if req.ServerID != server.ID {
			status := model.RuntimeStatus{ServerID: req.ServerID, State: model.RuntimeStateStopped}
			if req.Action == model.ServerActionLogs {
				status.Logs = "Recent server output"
			}

			if req.Action == model.ServerActionBackup {
				status.Operation, status.OperationID, status.OperationState = req.Action, req.OperationID, model.OperationRunning
				status.Busy = true
			}

			return status, nil
		}

		switch req.Action {
		case model.ServerActionStart:
			current.Store(&model.RuntimeStatus{ServerID: req.ServerID, State: "running", Busy: true, OperationID: req.OperationID, Operation: req.Action, OperationState: "running"})
		case model.ServerActionStop:
			stoppedInstaller.Store(current.Load().Operation == model.ServerActionInstall)
		}

		if status := current.Load(); status != nil {
			return *status, nil
		}

		return model.RuntimeStatus{ServerID: req.ServerID, State: "stopped"}, nil
	}

	panel := httptest.NewTLSServer(f.panel)
	t.Cleanup(panel.Close)

	secrets := make(map[*mcp.ClientSession]string)
	connect := func(browser http.Handler, scopes string, capabilities ...string) (*mcp.ClientSession, database.APIToken) {
		t.Helper()

		token, secret := createTestAPIToken(t, browser, scopes)
		transport := &mcp.StreamableClientTransport{
			Endpoint:   panel.URL + "/mcp",
			HTTPClient: &http.Client{Transport: mcpTransport{panel.Client().Transport, secret, capabilities}},
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "campfire-integration", Version: "1"}, nil)

		session, err := client.Connect(t.Context(), transport, nil)
		if err != nil {
			t.Fatal(err)
		}

		secrets[session] = secret

		t.Cleanup(func() { _ = session.Close() })

		list, err := session.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}

		hasPower := slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == "set_server_power" })
		if hasPower != slices.Contains(capabilities, "power") {
			t.Fatalf("wrong power tool availability with capabilities %v", capabilities)
		}

		return session, token
	}

	call := func(client *mcp.ClientSession, name string, args any, wantFailure bool) string {
		t.Helper()

		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}

		out, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}

		if bytes.Contains(out, []byte(secrets[client])) {
			t.Fatalf("%s exposed the caller's bearer token", name)
		}

		if name == "list_server_log_alerts" && (bytes.Contains(out, []byte(privateLine)) || bytes.Contains(out, []byte(privatePath))) {
			t.Fatal("log alert tool exposed private evidence or an action path")
		}

		if result.IsError != wantFailure {
			t.Fatalf("%s: expected failure=%v; got %s", name, wantFailure, out)
		}

		if result.IsError {
			return string(out)
		}

		structured, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}

		return string(structured)
	}

	const permissions = `["server.view","server.operate","notifications.read"]`

	owner, token := connect(browser, permissions, "power")
	outsider, _ := connect(other, permissions)

	t.Run("shared read-only tools", func(t *testing.T) {
		// Both requests use the same capability set and therefore the same
		// cached SDK server, but must never see each other's inventory.
		for _, tc := range []struct {
			name, secret string
			visible      bool
		}{
			{"owner", secrets[owner], true},
			{"outsider", secrets[outsider], false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				const body = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_servers","arguments":{}}}`

				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")

				rec := httptest.NewRecorder()
				bearerAPI(f.panel, tc.secret).ServeHTTP(rec, req)

				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"structuredContent"`) || strings.Contains(rec.Body.String(), server.ID) != tc.visible {
					t.Fatalf("wrong inventory for %s: %d %s", tc.name, rec.Code, rec.Body)
				}

				if !strings.Contains(rec.Result().Header.Get("Cache-Control"), "no-store") {
					t.Fatal("authenticated tool results must not be stored")
				}
			})
		}
	})

	limited, _ := connect(browser, `["server.view"]`, "power", "create-server", "create-backup", "create-schedule")
	empty := map[string]string{}
	target := map[string]string{"server_id": server.ID}
	start := map[string]string{"server_id": server.ID, "action": "start"}

	for name, value := range map[string]string{"list_servers": server.ID, "list_notifications": message.Title} {
		if !strings.Contains(call(owner, name, empty, false), value) || strings.Contains(call(outsider, name, empty, false), value) {
			t.Fatalf("%s did not isolate the caller's data", name)
		}
	}

	call(outsider, "get_server_status", target, true)
	call(limited, "set_server_power", start, true)

	if current.Load() != nil {
		t.Fatal("denied start reached the runtime")
	}

	powerReceipt := func(args map[string]string) map[string]any {
		t.Helper()

		var receipt map[string]any
		if err := json.Unmarshal([]byte(call(owner, "set_server_power", args, false)), &receipt); err != nil {
			t.Fatal(err)
		}

		if receipt["dispatched"] != true || receipt["server_id"] != server.ID || receipt["action"] != args["action"] {
			t.Fatalf("unexpected dispatch receipt: %v", receipt)
		}

		return receipt
	}
	receipt := powerReceipt(start)

	dispatched := current.Load()
	if dispatched == nil || dispatched.OperationID == "" || receipt["operation_id"] != dispatched.OperationID || receipt["operation_state"] != "running" {
		t.Fatalf("start receipt does not identify the dispatched operation: %v", receipt)
	}

	if status := call(owner, "get_server_status", target, false); !strings.Contains(status, `"ready":false`) || !strings.Contains(status, `"state":"running"`) {
		t.Fatal("starting server reported as ready or missing its current state")
	}

	type entry struct{ Key, Kind, Title, State string }

	var activity struct{ Items []entry }
	if err := json.Unmarshal([]byte(call(owner, "list_server_activity", target, false)), &activity); err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(activity.Items, entry{"operation:" + dispatched.OperationID, "operation", "start", "running"}) {
		t.Fatalf("missing tracked start operation in activity: %+v", activity.Items)
	}

	detail := call(owner, "get_server_activity", map[string]string{"server_id": server.ID, "key": "operation:" + dispatched.OperationID}, false)

	var decoded struct {
		Key       string
		Operation struct{ Action, State string }
	}
	if err := json.Unmarshal([]byte(detail), &decoded); err != nil || decoded.Key != "operation:"+dispatched.OperationID || decoded.Operation.Action != "start" || decoded.Operation.State != "running" {
		t.Fatalf("unexpected start activity detail: %s (%v)", detail, err)
	}

	current.Store(&model.RuntimeStatus{ServerID: server.ID, State: "installing", Busy: true, OperationID: "installer-run", Operation: model.ServerActionInstall, OperationState: "running"})
	stop := powerReceipt(map[string]string{"server_id": server.ID, "action": "stop"})
	_, hasID := stop["operation_id"]

	_, hasState := stop["operation_state"]
	if !stoppedInstaller.Load() || hasID || hasState {
		t.Fatalf("expected installer cancellation without a separate stop operation: %v", stop)
	}

	var count int64
	if err := f.db.ORM().Model(&database.AuditEvent{}).Where("action = ? AND target = ? AND api_token_id = ? AND user_id = ? AND outcome = ?", "server.start", "server:"+server.ID, token.ID, operator.ID, audit.Accepted).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("expected one dispatch attributed to this user and token: %d, %v", count, err)
	}

	expectAccess(t, f.admin, "DELETE", fmt.Sprintf("%s/%d", members, operator.ID), "", http.StatusNoContent)
	call(owner, "get_server_status", target, true)
	expectAccess(t, browser, "DELETE", fmt.Sprintf("/api/v1/tokens/%d", token.ID), "", http.StatusNoContent)

	if _, err := owner.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_servers", Arguments: empty}); err == nil || strings.Contains(err.Error(), secrets[owner]) {
		t.Fatal("revoked token was accepted or disclosed")
	}

	admin, _ := connect(f.admin, `["*"]`, "console", "create-server", "create-schedule", "create-backup")
	readOnlyAdmin, _ := connect(f.admin, `["server.view"]`, "create-server", "create-schedule", "create-backup")
	alert := model.DetectedLogAlert{
		ID: strings.Repeat("a", 64), RuleKey: strings.Repeat("b", 64), ExecutionID: strings.Repeat("c", 64),
		Phase: model.LogRuntime, Title: "Connection failed", Message: "Review the connection settings", Severity: model.LogError,
		DetectedAt: 1, Line: privateLine, Action: &model.LogAlertAction{Type: model.LogOpenFile, Path: privatePath},
	}

	observation := model.LogObservation{Executions: map[model.LogPhase]string{model.LogRuntime: alert.ExecutionID}, Alerts: []model.DetectedLogAlert{alert}}
	if err := repository.NewLogAlertRepository(f.db.ORM()).Observe(t.Context(), spark.ID, server.ID, observation, false); err != nil {
		t.Fatal(err)
	}

	raw := request(f.admin, "GET", "/api/v1/servers/"+server.ID+"/log-alerts", "")
	if raw.Code != http.StatusOK || !strings.Contains(raw.Body.String(), privateLine) || !strings.Contains(raw.Body.String(), privatePath) {
		t.Fatal("console-authorized panel response did not include the seeded evidence")
	}

	if page := call(admin, "list_server_log_alerts", target, false); !strings.Contains(page, alert.Title) || !strings.Contains(page, alert.Message) {
		t.Fatal("log alert tool omitted rule guidance")
	}

	verifyMCPCreation(t, f, call, admin, readOnlyAdmin, spark.ID, ember.ID, server.ID)
}

// Use the created resource IDs in subsequent calls, not just a successful HTTP receipt.
func verifyMCPCreation(t *testing.T, f *accessFixture, call func(*mcp.ClientSession, string, any, bool) string, admin, limited *mcp.ClientSession, sparkID, emberID, originalID string) {
	t.Helper()

	provision := call(admin, "get_provisioning_options", map[string]string{"spark_id": sparkID, "ember_id": emberID}, false)
	if !strings.Contains(provision, "alpine:3.22") || !strings.Contains(provision, "SECONDS") {
		t.Fatal("provisioning did not expose the choices required for this Ember")
	}

	create := map[string]any{
		"spark_id": sparkID, "ember_id": emberID, "name": "Created over MCP", "image": "alpine:3.22",
		"cpu_limit": 1, "memory_mb": 1024, "disk_mb": 10240, "variables": map[string]string{"SECONDS": "7200"},
		"ports": []model.ServerPort{{BindIP: "0.0.0.0", HostPort: 25566, ContainerPort: 25565, Protocol: model.NetworkTCP}},
	}
	forbidden := func(name string, args any) {
		t.Helper()

		if result := call(limited, name, args, true); !strings.Contains(result, "(HTTP 403)") {
			t.Fatalf("%s returned a non-permission error: %s", name, result)
		}
	}
	forbidden("create_server", create)

	var serverCount int64
	if err := f.db.ORM().Model(&database.Server{}).Count(&serverCount).Error; err != nil || serverCount != 1 {
		t.Fatalf("expected only the original server after denied creation: count=%d, err=%v", serverCount, err)
	}

	var created struct {
		ID string `json:"server_id"`
	}
	if err := json.Unmarshal([]byte(call(admin, "create_server", create, false)), &created); err != nil || created.ID == "" || created.ID == originalID {
		t.Fatal("invalid server creation receipt", err)
	}

	target := map[string]string{"server_id": created.ID}
	if details := call(limited, "get_server_details", target, false); !strings.Contains(details, created.ID) {
		t.Fatal("restricted token could not identify the target server")
	}

	if details := call(admin, "get_server_details", target, false); !strings.Contains(details, "Created over MCP") || strings.Contains(details, `"7200"`) {
		t.Fatal("server details did not safely identify new server")
	}

	if fleet := call(admin, "get_fleet_monitoring", map[string]string{}, false); !strings.Contains(fleet, created.ID) || !strings.Contains(fleet, originalID) {
		t.Fatal("fleet snapshot missing visible servers")
	}

	if metrics := call(admin, "get_server_metrics", target, false); !strings.Contains(metrics, `"memory_bytes":null`) {
		t.Fatal("missing memory sample reported as a measurement")
	}

	if console := call(admin, "get_server_console", target, false); !strings.Contains(console, "Recent server output") {
		t.Fatal("authorized console read missing Spark output")
	}

	call(admin, "get_server_metric_history", target, false)
	call(admin, "get_server_availability_history", target, false)
	call(admin, "get_backup_policy", target, false)

	for _, name := range []string{"list_server_backups", "list_server_jobs", "list_server_log_alerts", "list_schedule_executions"} {
		if page := call(admin, name, target, false); !strings.Contains(page, `"items":[]`) {
			t.Fatalf("%s returned entries for a new server", name)
		}
	}

	schedule := map[string]any{"server_id": created.ID, "name": "Daily backup", "action": "backup", "cron_expression": "0 4 * * *", "time_zone": "UTC", "enabled": false, "backup_mode": "full"}
	forbidden("create_schedule", schedule)

	if listing := call(admin, "list_schedules", target, false); strings.Contains(listing, "Daily backup") {
		t.Fatal("denied schedule was persisted")
	}

	var saved struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(call(admin, "create_schedule", schedule, false)), &saved); err != nil || saved.ID == "" {
		t.Fatal("invalid schedule creation receipt", err)
	}

	if listing := call(admin, "list_schedules", target, false); !strings.Contains(listing, saved.ID) || !strings.Contains(listing, `"enabled":false`) {
		t.Fatal("created disabled schedule absent from schedule list")
	}

	if listing := call(limited, "list_schedules", target, false); !strings.Contains(listing, `"items":[]`) {
		t.Fatal("server.view token could read schedules over MCP")
	}

	backup := map[string]string{"server_id": created.ID, "mode": "full"}
	calls := f.runtime.calls.Load()

	forbidden("create_backup", backup)

	if f.runtime.calls.Load() != calls {
		t.Fatal("denied backup reached the runtime")
	}

	if page := call(admin, "list_schedule_executions", target, false); !strings.Contains(page, `"items":[]`) {
		t.Fatal("denied backup created a tracked operation")
	}

	if result := call(admin, "create_backup", backup, false); !strings.Contains(result, `"dispatched":true`) || !strings.Contains(result, `"operation_id"`) {
		t.Fatal("backup dispatch did not identify the tracked backup operation")
	}

	if audit := call(admin, "list_audit", map[string]string{"target": "server:" + created.ID}, false); !strings.Contains(audit, `"server.backup"`) {
		t.Fatal("backup missing from authorized audit history")
	}
}
