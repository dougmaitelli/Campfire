package service

import (
	"encoding/json"
	"testing"
	"time"

	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

func TestRuntimeStatusEvidenceStaysOnSparkTransport(t *testing.T) {
	activity, _, remote, owner := activityFixture(t)
	remote.status.Crashes = []model.CrashRecord{{Console: "private crash output"}}
	remote.status.LogObservation = &model.LogObservation{Error: "monitor unavailable"}
	check := func(status model.RuntimeStatus, wantEvidence bool) {
		t.Helper()

		b, err := json.Marshal(status)
		if err != nil {
			t.Fatal(err)
		}

		var fields map[string]json.RawMessage
		if err := json.Unmarshal(b, &fields); err != nil {
			t.Fatal(err)
		}

		for _, key := range []string{"crashes", "log_observation"} {
			if (fields[key] != nil) != wantEvidence {
				t.Fatalf("%s present=%t, want %t", key, fields[key] != nil, wantEvidence)
			}
		}
	}
	check(remote.status, true)

	live, err := activity.deployment.Action(t.Context(), "game", model.ServerActionStatus)
	if err != nil {
		t.Fatal(err)
	}

	check(live, false)

	if live.LogMonitorError != "monitor unavailable" {
		t.Fatal("lost public monitor error")
	}

	cached, err := activity.deployment.RuntimeStatuses(t.Context(), owner)
	if err != nil || len(cached) != 1 {
		t.Fatal(cached, err)
	}

	check(cached[0], false)
}

func TestRuntimeStatusCacheRejectsStalePlacementAndConsoleContent(t *testing.T) {
	activity, _, _, owner := activityFixture(t)
	deployment := activity.deployment
	status := model.RuntimeStatus{ServerID: "game", State: model.RuntimeStateRunning, Ready: true, Logs: "private console", Metrics: &model.ResourceUsage{ServerID: "game"}}
	deployment.cacheStatus("node", status)

	rows, err := deployment.RuntimeStatuses(t.Context(), owner)
	if err != nil || len(rows) != 1 || rows[0].State != model.RuntimeStateRunning || rows[0].Logs != "" || rows[0].Metrics != nil {
		t.Fatal("cached status exposed console content or lost state", rows, err)
	}

	deployment.observed["game"] = time.Now().Add(-runtimeStatusLifetime)

	rows, err = deployment.RuntimeStatuses(t.Context(), owner)
	if err != nil || rows[0].State != model.RuntimeStateUnknown {
		t.Fatal("expired status remained current", rows, err)
	}

	deployment.cacheStatus("previous-node", status)

	rows, err = deployment.RuntimeStatuses(t.Context(), owner)
	if err != nil || rows[0].State != model.RuntimeStateUnknown {
		t.Fatal("status crossed Spark placement", rows, err)
	}

	owner.APITokenID = 1
	owner.TokenScopes = []model.PermissionID{accessperm.ServersCreate}

	rows, err = deployment.RuntimeStatuses(t.Context(), owner)
	if err != nil || len(rows) != 0 {
		t.Fatal("API token scopes leaked cached status", rows, err)
	}
}
