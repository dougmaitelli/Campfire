package model

import (
	"encoding/json"
	"os"
	"testing"
)

func TestRuntimeUpdateResultWireContract(t *testing.T) {
	data, err := os.ReadFile("testdata/runtime_update_results.json")
	if err != nil {
		t.Fatal(err)
	}

	var wire map[string]string
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}

	results := map[string]RuntimeUpdateResult{
		"Unchanged":      RuntimeUpdateUnchanged,
		"Updated":        RuntimeUpdateUpdated,
		"RolledBack":     RuntimeUpdateRolledBack,
		"RollbackFailed": RuntimeUpdateRollbackFailed,
	}
	if len(wire) != len(results) {
		t.Fatalf("unexpected runtime update result catalog: %v", wire)
	}

	for name, result := range results {
		data, err := json.Marshal(RuntimeStatus{RuntimeUpdateResult: result})
		if err != nil {
			t.Fatal(err)
		}

		var status struct {
			Result string `json:"runtime_update_result"`
		}
		if err := json.Unmarshal(data, &status); err != nil {
			t.Fatal(err)
		}

		if status.Result == "" || status.Result != wire[name] {
			t.Errorf("%s serialized as %q, want %q", name, status.Result, wire[name])
		}
	}
}

func TestRuntimeStatusFileSystemBusyRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name string
		json string
		want bool
	}{
		{"idle", `{"server_id":"game","busy":false,"file_system_busy":false}`, false},
		{"power operation", `{"server_id":"game","busy":true,"file_system_busy":false}`, false},
		{"filesystem operation", `{"server_id":"game","busy":true,"file_system_busy":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var status RuntimeStatus
			if err := json.Unmarshal([]byte(tc.json), &status); err != nil {
				t.Fatal(err)
			}

			if status.FileSystemBusy != tc.want || status.ServerID != "game" {
				t.Fatalf("incorrect decoded runtime status: %+v", status)
			}

			data, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}

			var forwarded struct {
				FileSystemBusy *bool `json:"file_system_busy"`
			}
			if err := json.Unmarshal(data, &forwarded); err != nil {
				t.Fatal(err)
			}

			if forwarded.FileSystemBusy == nil || *forwarded.FileSystemBusy != tc.want {
				t.Fatalf("filesystem busy state lost when forwarding: %s", data)
			}
		})
	}
}
