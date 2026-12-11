//go:build mcpintegration

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise the shipped command over actual stdin/stdout, with normal TLS and token authentication.
func TestMCPStdioPanelAccess(t *testing.T) {
	f := newAccessFixtureWithServices(t, true, func(deployment *service.DeploymentService, activity *service.ActivityService) {
		deployment.Activity = activity
	})
	operator, browser := f.user("operator", database.UserRole)
	_, other := f.user("outsider", database.UserRole)
	_, _, config := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, config))

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil || response.Code != http.StatusCreated {
		t.Fatal("could not create server", response.Code, err)
	}

	members := "/api/v1/servers/" + server.ID + "/members"
	expectAccess(t, f.admin, "POST", members, `{"username":"operator","role_id":5}`, http.StatusOK)
	message := database.Notification{Kind: "alert", TargetType: "server", TargetID: server.ID, Severity: "warning", Title: "Private maintenance notice", CreatedAt: 1}
	if err := repository.NewNotificationRepository(f.db.ORM()).Emit(t.Context(), &message, false); err != nil {
		t.Fatal(err)
	}

	var current atomic.Pointer[model.RuntimeStatus]
	var stoppedInstaller atomic.Bool
	f.runtime.execute = func(_ context.Context, req model.RuntimeRequest) (model.RuntimeStatus, error) {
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
	dir := t.TempDir()
	ca := filepath.Join(dir, "panel.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: panel.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(dir, "campfire-mcp")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "campfire/cmd/campfire-mcp").CombinedOutput(); err != nil {
		t.Fatalf("build MCP: %v: %s", err, out)
	}

	secrets := make(map[*mcp.ClientSession]string)
	connect := func(browser http.Handler, scopes string, power bool) (*mcp.ClientSession, database.APIToken) {
		t.Helper()

		token, secret := createTestAPIToken(t, browser, scopes)
		cmd := exec.CommandContext(t.Context(), bin)
		if power {
			cmd.Args = append(cmd.Args, "--allow-power")
		}

		var diagnostics bytes.Buffer
		cmd.Stderr = &diagnostics
		cmd.Env = append(os.Environ(), "CAMPFIRE_URL="+panel.URL, "CAMPFIRE_TOKEN="+secret, "SSL_CERT_FILE="+ca)
		client := mcp.NewClient(&mcp.Implementation{Name: "campfire-integration", Version: "1"}, nil)
		session, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		secrets[session] = secret

		t.Cleanup(func() {
			_ = session.Close()
			if strings.Contains(diagnostics.String(), secret) {
				t.Error("MCP diagnostics exposed the bearer token")
			}
		})

		list, err := session.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}

		hasPower := slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == "set_server_power" })
		if hasPower != power {
			t.Fatalf("expected power tool availability %v", power)
		}

		return session, token
	}

	call := func(client *mcp.ClientSession, name string, args map[string]string, wantFailure bool) string {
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
		if result.IsError != wantFailure {
			t.Fatalf("%s: expected failure=%v; got %s", name, wantFailure, out)
		}

		structured, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		return string(structured)
	}

	const permissions = `["server.view","server.operate","notifications.read"]`
	owner, token := connect(browser, permissions, true)
	outsider, _ := connect(other, permissions, false)
	limited, _ := connect(browser, `["server.view"]`, true)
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
	call(owner, "list_servers", empty, true)
}
