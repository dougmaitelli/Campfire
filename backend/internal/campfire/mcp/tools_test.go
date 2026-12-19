package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func toolsClient(t *testing.T, allowPower bool, handler http.HandlerFunc) *sdk.ClientSession {
	t.Helper()
	return toolsClientWithOptions(t, toolOptions{Power: allowPower}, handler)
}

func toolsClientWithOptions(t *testing.T, opts toolOptions, handler http.HandlerFunc) *sdk.ClientSession {
	t.Helper()

	panel := &panelAPI{routes: handler}
	serverTransport, clientTransport := sdk.NewInMemoryTransports()

	server, err := newServer(panel, opts).Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = server.Close() })

	client := sdk.NewClient(&sdk.Implementation{Name: "tests", Version: "1"}, nil)

	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = session.Close() })

	return session
}

func callTool(t *testing.T, client *sdk.ClientSession, name string, args any) *sdk.CallToolResult {
	t.Helper()

	result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}

	return result
}

func resultObject[T any](t *testing.T, result *sdk.CallToolResult) T {
	t.Helper()

	if result.IsError || result.StructuredContent == nil {
		t.Fatalf("expected structured success, got %+v", result)
	}

	// Check both structured results and their SDK-generated text fallback.
	whole, err := json.Marshal(result)
	if err != nil || strings.Contains(string(whole), "PRIVATE_SENTINEL") {
		t.Fatalf("tool leaked private data or its result was not JSON: %v", err)
	}

	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}

	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}

	return out
}

func TestToolDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts toolOptions
	}{
		{"default", toolOptions{}}, {"power", toolOptions{Power: true}},
		{"console", toolOptions{Console: true}}, {"server", toolOptions{CreateServer: true}},
		{"backup", toolOptions{CreateBackup: true}}, {"schedule-power", toolOptions{CreateSchedule: true, Power: true}},
		{"schedule-backup", toolOptions{CreateSchedule: true, CreateBackup: true}},
		{"schedule-without-action", toolOptions{CreateSchedule: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := toolsClientWithOptions(t, tc.opts, nil)

			caps := client.InitializeResult().Capabilities
			if caps == nil || caps.Tools == nil || caps.Tools.ListChanged {
				t.Fatalf("expected a static tool catalog, got %+v", caps)
			}

			gated := map[string]bool{
				"set_server_power": tc.opts.Power, "get_server_console": tc.opts.Console,
				"create_server": tc.opts.CreateServer, "create_backup": tc.opts.CreateBackup,
				"create_schedule": tc.opts.CreateSchedule && (tc.opts.Power || tc.opts.CreateBackup),
			}

			var names []string

			for tool, err := range client.Tools(t.Context(), nil) {
				if err != nil {
					t.Fatal(err)
				}

				names = append(names, tool.Name)
				power := tool.Name == "set_server_power"

				write := power || strings.HasPrefix(tool.Name, "create_")
				if tool.OutputSchema == nil || tool.Annotations == nil || tool.Annotations.ReadOnlyHint == write {
					t.Fatalf("invalid contract for %s: %+v", tool.Name, tool)
				}

				if power {
					if tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
						t.Fatal("power tool lacks destructive hint")
					}

					data, err := json.Marshal(tool.InputSchema)
					if err != nil {
						t.Fatal(err)
					}

					var schema struct {
						Properties map[string]struct{ Enum []string } `json:"properties"`
						Required   []string                           `json:"required"`
					}
					if err := json.Unmarshal(data, &schema); err != nil {
						t.Fatal(err)
					}

					slices.Sort(schema.Required)

					if !slices.Equal(schema.Required, []string{"action", "server_id"}) || !slices.Equal(schema.Properties["action"].Enum, []string{"start", "stop", "restart"}) {
						t.Fatalf("unsafe advertised power contract: %s", data)
					}
				}
			}

			for name, enabled := range gated {
				if slices.Contains(names, name) != enabled {
					t.Fatalf("%s: advertised=%v, want %v", name, !enabled, enabled)
				}
			}
		})
	}
}

func TestToolsRejectUnrecognizedControlsAndUnsafeTargets(t *testing.T) {
	client := toolsClient(t, true, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid arguments reached panel: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusBadRequest)
	})

	for _, id := range []string{"", ".", "..", "a/b", `a\b`, "%2e%2e", "a%252fb", "a?query", "a#fragment", "a\n", "https://other", strings.Repeat("x", 129)} {
		if result := callTool(t, client, "get_server_status", map[string]any{"server_id": id}); !result.IsError {
			t.Errorf("accepted server ID %q", id)
		}
	}

	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"get_server_status", map[string]any{}},
		{"list_server_activity", map[string]any{"server_id": "abc", "before": "old-cursor"}},
		{"list_servers", map[string]any{"page_size": 101}},
		{"list_servers", map[string]any{"page_size": 0}},
		{"list_notifications", map[string]any{"page": 0}},
		{"list_notifications", map[string]any{"page": 2147483647, "page_size": 100}},
		{"list_notifications", map[string]any{"mark_read": true}},
		{"set_server_power", map[string]any{"server_id": "abc", "action": "kill"}},
		{"set_server_power", map[string]any{"server_id": "abc", "action": "START"}},
		{"set_server_power", map[string]any{"server_id": []string{"abc", "def"}, "action": "stop"}},
		{"set_server_power", map[string]any{"action": "stop"}},
		{"set_server_power", map[string]any{"server_id": "abc"}},
		{"set_server_power", map[string]any{"server_id": "abc", "action": "stop", "url": "https://other"}},
	} {
		if result := callTool(t, client, tc.name, tc.args); !result.IsError {
			t.Errorf("%s accepted %+v", tc.name, tc.args)
		}
	}
}

func TestInventoryKeepsLastPageAndExcludesConfiguration(t *testing.T) {
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/v1/servers/summary?page=2&page_size=2":
			_, _ = io.WriteString(w, `{"items":[{"id":"s-3","name":"My game","status":"running","startup_command":"PRIVATE_SENTINEL"}],"pagination":{"page":2,"page_size":2,"total_items":3,"total_pages":2}}`)
		case "GET /api/v1/servers/summary?page=3&page_size=2":
			_, _ = io.WriteString(w, `{"items":[],"pagination":{"page":3,"page_size":2,"total_items":3,"total_pages":2}}`)
		default:
			t.Errorf("incorrect inventory request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	result := callTool(t, client, "list_servers", map[string]any{"page": 2, "page_size": 2})
	page := resultObject[pageResult[serverSummary]](t, result)

	if !slices.Equal(page.Items, []serverSummary{{"s-3", "My game", "running"}}) || page.Pagination != (pageMetadata{2, 2, 3, 2}) {
		t.Fatalf("incorrect last inventory page: %+v", page)
	}

	result = callTool(t, client, "list_servers", map[string]any{"page": 3, "page_size": 2})
	page = resultObject[pageResult[serverSummary]](t, result)

	if page.Items == nil || len(page.Items) != 0 || page.Pagination != (pageMetadata{3, 2, 3, 2}) {
		t.Fatalf("incorrect empty inventory page: %+v", page)
	}
}

func TestHistoryToolsPreservePanelPages(t *testing.T) {
	longText := strings.Repeat("界", 250)
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("page") != "3" || r.URL.Query().Get("page_size") != "1" {
			t.Errorf("incorrect history query: %s %s", r.Method, r.URL)
		}

		var item string

		switch r.URL.Path {
		case "/api/v1/servers/s_1/activity":
			item = `{"key":"operation:r","kind":"operation","state":"running","title":"restart","created_at":41,"destination":"PRIVATE_SENTINEL"}`
		case "/api/v1/notifications":
			if r.URL.Query().Get("unread") != "true" {
				t.Error("unread filter not forwarded")
			}

			item = `{"id":167,"title":"server alert","body":"` + longText + `","target_id":"s_1","source_key":"PRIVATE_SENTINEL"}`
		default:
			t.Errorf("unexpected endpoint: %s", r.URL)
		}

		_, _ = fmt.Fprintf(w, `{"items":[%s],"pagination":{"page":3,"page_size":1,"total_items":7,"total_pages":7}}`, item)
	})

	activity := resultObject[pageResult[activitySummary]](t, callTool(t, client, "list_server_activity", map[string]any{"server_id": "s_1", "page": 3, "page_size": 1}))
	if activity.Pagination != (pageMetadata{3, 1, 7, 7}) || len(activity.Items) != 1 || activity.Items[0] != (activitySummary{"operation:r", "operation", "restart", "running", 41}) {
		t.Fatalf("incorrect activity projection: %+v", activity)
	}

	// Decode to ordinary strings: the client should see the adapter's limit,
	// not truncate the result a second time with a server-side unmarshaller.
	type inboxItem struct {
		ID   int64  `json:"id"`
		Body string `json:"body"`
	}

	inbox := resultObject[pageResult[inboxItem]](t, callTool(t, client, "list_notifications", map[string]any{"unread": true, "page": 3, "page_size": 1}))
	if inbox.Pagination != (pageMetadata{3, 1, 7, 7}) || len(inbox.Items) != 1 || inbox.Items[0].ID != 167 {
		t.Fatalf("incorrect inbox projection: %+v", inbox)
	}

	body := inbox.Items[0].Body
	if len(body) > maxDisplayBytes || !strings.HasSuffix(body, "…") || strings.ContainsRune(body, utf8.RuneError) || !strings.HasPrefix(longText, strings.TrimSuffix(body, "…")) {
		t.Fatalf("bad truncation of multibyte text: %q", body)
	}
}

func TestPowerDispatchAndLiveReadiness(t *testing.T) {
	client := toolsClient(t, true, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/servers/server_1/actions":
			var payload map[string]string
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !reflect.DeepEqual(payload, map[string]string{"action": "restart"}) {
				t.Errorf("incorrect power request body: %v, %v", payload, err)
			}

			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"server_id":"server_1","state":"starting","operation":"restart","operation_id":"op-1","operation_state":"pending","progress":"PRIVATE_SENTINEL"}`)
		case "GET /api/v1/servers/server_1/status":
			_, _ = io.WriteString(w, `{"server_id":"server_1","state":"running","ready":false,"busy":true,"operation":"restart","operation_id":"op-1","operation_state":"running","logs":"PRIVATE_SENTINEL","error":"PRIVATE_SENTINEL"}`)
		case "POST /api/v1/servers/uncertain/actions":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
	})

	receipt := resultObject[powerReceipt](t, callTool(t, client, "set_server_power", map[string]string{"server_id": "server_1", "action": "restart"}))
	if receipt != (powerReceipt{"server_1", "restart", true, "op-1", "pending"}) {
		t.Fatalf("unexpected dispatch receipt: %+v", receipt)
	}

	status := resultObject[statusResult](t, callTool(t, client, "get_server_status", map[string]string{"server_id": "server_1"}))
	if status != (statusResult{statusFields: statusFields{"server_1", "running", false, true, "op-1", "restart", "running"}, HasError: true}) {
		t.Fatalf("incorrect live status: %+v", status)
	}

	bad := callTool(t, client, "set_server_power", map[string]string{"server_id": "uncertain", "action": "start"})

	data, err := json.Marshal(bad.Content)
	if err != nil || !bad.IsError || !strings.Contains(string(data), "outcome unknown") {
		t.Fatalf("missing uncertainty on invalid 202: %s (%v)", data, err)
	}
}

func TestStopReceiptDoesNotClaimInterruptedOperation(t *testing.T) {
	for _, op := range []string{"install", "reinstall", "update"} {
		t.Run(op, func(t *testing.T) {
			client := toolsClient(t, true, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
				_, _ = fmt.Fprintf(w, `{"server_id":"s","state":"stopping","operation":%q,"operation_id":"existing-installer","operation_state":"running"}`, op)
			})

			got := resultObject[map[string]any](t, callTool(t, client, "set_server_power", map[string]string{"server_id": "s", "action": "stop"}))
			if !reflect.DeepEqual(got, map[string]any{"server_id": "s", "action": "stop", "dispatched": true}) {
				t.Fatalf("stop receipt claimed an installer operation: %+v", got)
			}
		})
	}
}

func TestStatusReportsErrorsWithoutExposingDiagnosticText(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fields   string
		hasError bool
		wantCode string
	}{
		{"known code", `"error_code":"operation_failed"`, true, "operation_failed"},
		{"transfer error", `"operation":"transfer","error":"PRIVATE_SENTINEL"`, true, ""},
		{"unknown code", `"error_code":"PRIVATE_SENTINEL"`, true, ""},
		{"no error", `"has_error":true,"logs":"PRIVATE_SENTINEL"`, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := toolsClient(t, false, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"server_id":"s","state":"unknown",%s}`, tc.fields)
			})

			got := resultObject[map[string]any](t, callTool(t, client, "get_server_status", map[string]string{"server_id": "s"}))

			code, present := got["error_code"]
			if got["has_error"] != tc.hasError || present != (tc.wantCode != "") || (present && code != tc.wantCode) {
				t.Fatalf("incorrect status diagnostics: %+v", got)
			}
		})
	}
}
