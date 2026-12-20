package mcp

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestAutomationHistoryPages(t *testing.T) {
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}

		switch r.URL.Path {
		case schedulesPath:
			if r.URL.RawQuery != "server_id=game" {
				t.Errorf("unpaged schedule endpoint got %s", r.URL.RawQuery)
			}

			_, _ = io.WriteString(w, `[{"id":"a","server_id":"game"},{"id":"nightly","server_id":"game","action":"command","command":"PRIVATE_SENTINEL","cron_expression":"0 2 * * *","time_zone":"America/New_York","next_run_at":1800000000,"enabled":false,"only_when_running":true}]`)
		case schedulesPath + "/executions":
			if r.URL.RawQuery != "page=2&page_size=1&schedule_id=nightly&server_id=game" {
				t.Errorf("incorrect execution filter: %s", r.URL.RawQuery)
			}

			_, _ = io.WriteString(w, `{"items":[{"id":"run-1","schedule_id":"nightly","server_id":"game","recurring":true,"state":"failed","finished_at":901,"content":"PRIVATE_SENTINEL","message":"PRIVATE_SENTINEL"}],"pagination":{"page":2,"page_size":1,"total_pages":3,"total_items":3}}`)
		case "/api/v1/servers/game/jobs":
			if r.URL.RawQuery != "page=2&page_size=1" {
				t.Errorf("incorrect job paging: %s", r.URL.RawQuery)
			}

			_, _ = io.WriteString(w, `{"items":[{"id":"job","source_server_id":"game","type":"copy","status":"running","step":"copying","waiting_for_sparks":["destination"],"transferred_bytes":11000000000,"total_bytes":24000000000,"updated_at":900,"finished_at":null,"data":"PRIVATE_SENTINEL","error":"PRIVATE_SENTINEL"}],"pagination":{"page":2,"page_size":1,"total_pages":3,"total_items":3}}`)
		default:
			t.Errorf("unexpected automation path: %s", r.URL)
		}
	})
	args := map[string]any{"server_id": "game", "page": 2, "page_size": 1}

	schedules := resultObject[pageResult[scheduleSummary]](t, callTool(t, client, "list_schedules", args))
	if schedules.Pagination != (pageMetadata{2, 1, 2, 2}) || len(schedules.Items) != 1 {
		t.Fatal(schedules)
	}

	s := schedules.Items[0]
	if s.ID != "nightly" || s.Action != "command" || s.CronExpression != "0 2 * * *" || s.TimeZone != "America/New_York" || s.NextRunAt != 1800000000 || s.Enabled || !s.OnlyWhenRunning {
		t.Fatal(s)
	}

	jobs := resultObject[pageResult[jobSummary]](t, callTool(t, client, "list_server_jobs", args))
	if jobs.Pagination != (pageMetadata{2, 1, 3, 3}) || len(jobs.Items) != 1 {
		t.Fatal(jobs)
	}

	j := jobs.Items[0]
	if j.ID != "job" || j.Status != "running" || j.Step != "copying" || len(j.WaitingForSparks) != 1 || j.WaitingForSparks[0] != "destination" || j.TransferredBytes != 11000000000 || j.TotalBytes != 24000000000 || j.FinishedAt != nil {
		t.Fatal(j)
	}

	args["schedule_id"] = "nightly"

	runs := resultObject[pageResult[executionSummary]](t, callTool(t, client, "list_schedule_executions", args))
	if runs.Pagination != (pageMetadata{2, 1, 3, 3}) || len(runs.Items) != 1 || runs.Items[0].ID != "run-1" || runs.Items[0].State != "failed" || !runs.Items[0].Recurring || runs.Items[0].FinishedAt != 901 {
		t.Fatal(runs)
	}
}

func TestCreateScheduleTriggersAndOptions(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts toolOptions
		args map[string]any
	}{
		{"recurring backup", toolOptions{CreateSchedule: true, CreateBackup: true, Power: true}, map[string]any{"server_id": "game", "name": "Nightly", "action": "backup", "cron_expression": "0 2 * * *", "time_zone": "Europe/London", "enabled": false, "only_when_running": true, "backup_mode": "savedata", "backup_stop_server": true}},
		{"one-time restart", toolOptions{CreateSchedule: true, Power: true}, map[string]any{"server_id": "game", "name": "Restart", "action": "restart", "next_run_at": float64(2000000000), "enabled": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := toolsClientWithOptions(t, tc.opts, func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if r.Method != http.MethodPost || r.URL.Path != schedulesPath || r.URL.RawQuery != "" || json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body, tc.args) {
					t.Errorf("incorrect schedule create: %s %s %v", r.Method, r.URL, body)
				}

				w.WriteHeader(http.StatusCreated)

				created := maps.Clone(tc.args)
				created["id"], created["command"] = "new-schedule", "PRIVATE_SENTINEL"
				_ = json.NewEncoder(w).Encode(created)
			})

			out := resultObject[scheduleSummary](t, callTool(t, client, "create_schedule", tc.args))
			if out.ID != "new-schedule" || out.ServerID != "game" || string(out.Action) != tc.args["action"] || out.Enabled != tc.args["enabled"] {
				t.Fatal(out)
			}
		})
	}
}

func TestCreateScheduleRejectsUnsafeOrAmbiguousRequests(t *testing.T) {
	for _, tc := range []struct {
		action string
		power  bool
		backup bool
		extra  map[string]any
	}{
		{"command", true, true, nil}, {"kill", true, true, nil},
		{"plugin", true, true, nil},
		{"restart", true, true, map[string]any{"plugin_action": "notify"}},
		{"stop", false, true, nil}, {"backup", true, false, nil},
		{"backup", false, true, map[string]any{"backup_stop_server": true}},
		{"restart", true, true, map[string]any{"command": "hidden"}},
		{"start", true, true, map[string]any{"backup_stop_server": true}},
		{"backup", false, true, map[string]any{"cron_expression": "0 4 * * *"}},
		{"backup", false, true, map[string]any{"next_run_at": 0}},
	} {
		opts := toolOptions{CreateSchedule: true, Power: tc.power, Console: true, CreateBackup: tc.backup}
		client := toolsClientWithOptions(t, opts, func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("disallowed %s schedule reached panel: %s", tc.action, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		})
		args := map[string]any{"server_id": "game", "action": tc.action, "name": "Example", "enabled": false, "next_run_at": 123}
		maps.Copy(args, tc.extra)

		if result := callTool(t, client, "create_schedule", args); !result.IsError {
			t.Errorf("accepted schedule %v", args)
		}
	}
}

func TestCreateScheduleDeniedOrUnconfirmed(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{http.StatusForbidden, "PRIVATE_SENTINEL", "forbidden"},
		{http.StatusCreated, `{"server_id":"game","action":"start"}`, "outcome unknown"},
	} {
		client := toolsClientWithOptions(t, toolOptions{CreateSchedule: true, Power: true}, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		})
		result := callTool(t, client, "create_schedule", map[string]any{"server_id": "game", "name": "Start", "action": "start", "enabled": false, "next_run_at": 123})

		content, err := json.Marshal(result)
		if err != nil || !result.IsError || !strings.Contains(string(content), tc.want) || strings.Contains(string(content), "PRIVATE_SENTINEL") {
			t.Fatalf("unexpected response for status %d: %v (%v)", tc.status, result, err)
		}
	}
}
