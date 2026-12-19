package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestBackupListProjectsBothPanelFormats(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		catalog   bool
	}{
		{"catalog", `{"id":"b2","name":"second","mode":"savedata","state":"available","local":false,"remote":true,"pinned":false,"error":"PRIVATE_SENTINEL"`, true},
		{"local", `{"name":"second","kind":"file","mode":420,"backup_mode":"savedata","match":"PRIVATE_SENTINEL"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/servers/s/backups" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}

				_, _ = fmt.Fprintf(w, `{"server_id":"s","entries":[{"name":"first"},%s,"modified_at":"2026-02-03T12:34:56Z","size":5000000000}],"policy":{"secret":"PRIVATE_SENTINEL"}}`, tc.row)
			})

			page := resultObject[pageResult[map[string]any]](t, callTool(t, client, "list_server_backups", map[string]any{"server_id": "s", "page": 2, "page_size": 1}))
			if page.Pagination.TotalItems != 2 || len(page.Items) != 1 {
				t.Fatalf("incorrect last page: %+v", page)
			}

			item := page.Items[0]
			if item["name"] != "second" || item["modified_at"] != "2026-02-03T12:34:56Z" || item["size"] != 5e9 || item["mode"] != "savedata" || item["local"] != !tc.catalog {
				t.Fatalf("incorrect archive metadata: %+v", item)
			}

			if tc.catalog && (item["pinned"] != false || item["remote"] != true) || !tc.catalog && (item["pinned"] != nil || item["remote"] != nil) {
				t.Fatalf("incorrect catalog metadata: %+v", item)
			}
		})
	}
}

func TestBackupPolicySeparatesModeAndLocation(t *testing.T) {
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/servers/s/backup-policy" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}

		_, _ = io.WriteString(w, `{"policy":{"storage":"all","local_preset":"weekly","remote_keep_last":4,"savedata":{"local_keep_last":8,"remote_max_age_days":12,"url":"PRIVATE_SENTINEL"},"key":"PRIVATE_SENTINEL"},"s3_available":true}`)
	})

	got := resultObject[backupPolicyResult](t, callTool(t, client, "get_backup_policy", map[string]string{"server_id": "s"}))
	if !got.S3Available || got.Policy.Storage != "all" || got.Policy.LocalPreset != "weekly" || got.Policy.RemoteKeepLast != 4 || got.Policy.Savedata.LocalKeepLast != 8 || got.Policy.Savedata.RemoteMaxAgeDays != 12 {
		t.Fatalf("incorrect policy: %+v", got)
	}
}

func TestBackupDispatchReceipts(t *testing.T) {
	for _, tc := range []struct {
		name, server, operation string
		status                  int
	}{
		{"accepted", "s", "backup", 202}, {"other_operation", "s", "install", 202},
		{"wrong_server", "different", "backup", 202}, {"unexpected_status", "s", "backup", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			client := toolsClientWithOptions(t, toolOptions{CreateBackup: true}, func(w http.ResponseWriter, r *http.Request) {
				requests++

				var body map[string]string
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/servers/s/actions" || json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body, map[string]string{"action": "backup", "backup_mode": "savedata"}) {
					t.Errorf("incorrect dispatch: %s %s %v", r.Method, r.URL, body)
				}

				w.WriteHeader(tc.status)
				_, _ = fmt.Fprintf(w, `{"server_id":%q,"state":"running","operation":%q,"operation_id":"op","operation_state":"queued","logs":"PRIVATE_SENTINEL"}`, tc.server, tc.operation)
			})

			res := callTool(t, client, "create_backup", map[string]string{"server_id": "s", "mode": "savedata"})
			if requests != 1 {
				t.Fatalf("dispatch sent %d times", requests)
			}

			if tc.status != 202 || tc.server != "s" {
				data, err := json.Marshal(res.Content)
				if err != nil || !res.IsError || !strings.Contains(string(data), "outcome unknown") {
					t.Fatalf("expected uncertain outcome: %s (%v)", data, err)
				}

				return
			}

			got := resultObject[backupReceipt](t, res)

			want := backupReceipt{ServerID: "s", Mode: "savedata", Dispatched: true}
			if tc.operation == "backup" {
				want.OperationID, want.OperationState = "op", "queued"
			}

			if got != want {
				t.Fatalf("incorrect receipt: %+v", got)
			}
		})
	}
}
