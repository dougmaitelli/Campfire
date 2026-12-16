package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/spark/agent"
	"campfire/internal/spark/runtime"
)

const testRuntimeImageID = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type lifecycleDocker struct {
	mu    sync.Mutex
	state string
	fail  bool
}

type lifecycleQuota struct{}

func (lifecycleQuota) Prepare(context.Context, string, int64) error { return nil }
func (lifecycleQuota) Verify(context.Context, string, int64) error  { return nil }

func (d *lifecycleDocker) Run(_ context.Context, _ io.Reader, args ...string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.fail {
		return "", errors.New("Docker unavailable")
	}

	switch args[0] {
	case "image":
		if args[1] == "inspect" {
			return testRuntimeImageID, nil
		}
	case "inspect":
		if d.state == "" {
			return "no such object", errors.New("missing")
		}

		if args[2] == "{{.Image}}" {
			return testRuntimeImageID, nil
		}

		if strings.Contains(args[2], ".HostConfig.RestartPolicy") {
			return args[len(args)-1] + " unless-stopped", nil
		}

		return d.state, nil
	case "create":
		d.state = "created"
	case "start":
		d.state = "running"
	case "stop", "kill":
		d.state = "exited"
	case "rm":
		d.state = ""
	case "logs":
		return "Ready", nil
	}

	return "", nil
}

func runtimeUpdateBody(revision string) string {
	return fmt.Sprintf(`{"action":"update_runtime","expected_deployment_revision":%q}`, revision)
}

func TestRuntimeImageUpdateRequiresReviewedDeployment(t *testing.T) {
	f := newAccessFixture(t)
	_, ember, input := serverFixture(t, f.admin)
	ember.Images["New"] = "alpine:3.23"
	definition, err := json.Marshal(ember)
	if err != nil {
		t.Fatal(err)
	}

	expectAccess(t, f.admin, "PUT", "/api/v1/embers/"+ember.ID, string(definition), http.StatusCreated)
	created := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))
	var server model.Server
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &server) != nil {
		t.Fatal(created.Code, created.Body)
	}

	base := "/api/v1/servers/" + server.ID
	expectAccess(t, f.admin, "POST", base+"/configuration", `{}`, http.StatusOK)
	f.runtime.status = func(q model.RuntimeRequest) (model.RuntimeStatus, error) {
		return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateRunning, CanUpdateRuntime: true}, nil
	}

	review := func() string {
		t.Helper()
		response := request(f.admin, "GET", base, "")
		var detail model.Server
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &detail) != nil || detail.DeploymentRevision == "" || detail.Image != input.Image {
			t.Fatal(response.Code, response.Body)
		}
		return detail.DeploymentRevision
	}

	for _, change := range []func(){
		func() { input.Image = "alpine:3.23" },
		func() { input.MemoryMB-- },
	} {
		revision := review()
		change()
		expectAccess(t, f.admin, "PUT", base, configJSON(t, input), http.StatusOK)

		before := f.runtime.calls.Load()
		response := request(f.admin, "POST", base+"/actions", runtimeUpdateBody(revision))
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "review") || f.runtime.calls.Load() != before {
			t.Fatalf("stale confirmation should require another review without reaching Spark: %d %s", response.Code, response.Body)
		}
	}

	// Replace the Ember after the initial comparison but before delivery.
	revision := review()
	ember.Startup = "sleep {{SECONDS}} # changed during preflight"
	definition, err = json.Marshal(ember)
	if err != nil {
		t.Fatal(err)
	}
	f.runtime.configure = func(model.Deployment) { t.Fatal("delivered an unreviewed Ember") }
	f.runtime.execute = func(_ context.Context, q model.RuntimeRequest) (model.RuntimeStatus, error) {
		if q.Action != model.ServerActionStatus {
			t.Fatalf("unreviewed action: %s", q.Action)
		}
		expectAccess(t, f.admin, "PUT", "/api/v1/embers/"+ember.ID, string(definition), http.StatusCreated)
		return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateRunning, CanUpdateRuntime: true}, nil
	}
	expectAccess(t, f.admin, "POST", base+"/actions", runtimeUpdateBody(revision), http.StatusConflict)
	f.runtime.execute = nil

	revision = review()
	var delivered string
	f.runtime.configure = func(d model.Deployment) { delivered = model.DeploymentHash(d) }
	expectAccess(t, f.admin, "POST", base+"/actions", runtimeUpdateBody(revision), http.StatusAccepted)
	if delivered != revision {
		t.Fatalf("delivered %q instead of reviewed deployment %q", delivered, revision)
	}
}

func TestRuntimeImageUpdateRequiresAnEligibleInstalledServer(t *testing.T) {
	f := newAccessFixture(t)
	_, _, input := serverFixture(t, f.admin)
	created := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &server) != nil {
		t.Fatal(created.Code, created.Body)
	}

	url := "/api/v1/servers/" + server.ID + "/actions"
	f.runtime.configure = func(model.Deployment) { t.Fatal("rejected action delivered configuration") }

	for _, body := range []string{
		`{"action":"update_runtime"}`,
		runtimeUpdateBody(""),
		runtimeUpdateBody("  "),
		`{"action":"update_runtime","expected_deployment_revision":null}`,
		`{"action":"start","expected_deployment_revision":""}`,
		`{"action":"restart","expected_deployment_revision":null}`,
		fmt.Sprintf(`{"action":"start","expected_deployment_revision":%q}`, server.DeploymentRevision),
		fmt.Sprintf(`{"action":"update_runtime","expected_deployment_revision":%q,"image":"unapproved:latest"}`, server.DeploymentRevision),
		fmt.Sprintf(`{"action":"update_runtime","expected_deployment_revision":%q,"mode":"clean"}`, server.DeploymentRevision),
		fmt.Sprintf(`{"action":"update_runtime","expected_deployment_revision":%q,"backup":"unrelated"}`, server.DeploymentRevision),
	} {
		expectAccess(t, f.admin, "POST", url, body, http.StatusBadRequest)
	}

	for _, tc := range []struct {
		status model.RuntimeStatus
		code   int
	}{
		{model.RuntimeStatus{State: model.RuntimeStateNotInstalled}, http.StatusBadRequest},
		{model.RuntimeStatus{State: model.RuntimeStateStopped, UpdateIncomplete: true}, http.StatusBadRequest},
		{model.RuntimeStatus{State: model.RuntimeStateRunning, Busy: true, Operation: model.ServerActionBackup}, http.StatusConflict},
		{model.RuntimeStatus{State: model.RuntimeStateStopped, RuntimeRecoveryPending: true}, http.StatusConflict},
		{model.RuntimeStatus{State: model.RuntimeStateRunning}, http.StatusConflict}, // older Spark
	} {
		f.runtime.status = func(q model.RuntimeRequest) (model.RuntimeStatus, error) {
			tc.status.ServerID = q.ServerID
			return tc.status, nil
		}
		expectAccess(t, f.admin, "POST", url, runtimeUpdateBody(server.DeploymentRevision), tc.code)
	}
}

func TestRuntimeImageUpdateActivityAndGameState(t *testing.T) {
	f := newAccessFixtureWithServices(t, true, func(d *service.DeploymentService, a *service.ActivityService) { d.Activity = a })
	_, _, input := serverFixture(t, f.admin)
	input.GameIntegration = true
	created := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &server) != nil {
		t.Fatal(created.Code, created.Body)
	}

	frame := protocol.GameFrame{ID: "state", ServerID: server.ID, Publication: model.GamePublication{Version: 1, State: &model.GameState{Players: new(4)}}}
	if err := f.games.Receive(t.Context(), server.SparkID, frame); err != nil {
		t.Fatal(err)
	}

	base := "/api/v1/servers/" + server.ID
	status := model.RuntimeStatus{ServerID: server.ID, State: model.RuntimeStateRunning, CanUpdateRuntime: true}

	var delivered string
	f.runtime.configure = func(d model.Deployment) { delivered = d.Configuration.Image }
	f.runtime.execute = func(_ context.Context, q model.RuntimeRequest) (model.RuntimeStatus, error) {
		if q.Action == model.ServerActionStatus {
			return status, nil
		}

		if delivered != input.Image || q.Action != model.ServerActionUpdateRuntime || q.Content != "" || q.OperationID == "" {
			t.Fatalf("expected the saved image before a tracked runtime update, got %q, %+v", delivered, q)
		}

		delivered = ""
		status = model.RuntimeStatus{ServerID: server.ID, State: model.RuntimeStateRunning, Operation: q.Action, OperationID: q.OperationID, OperationState: model.OperationRunning, Busy: true}

		return status, nil
	}

	for _, tc := range []struct {
		result         model.RuntimeUpdateResult
		reported       model.OperationState
		state, message string
	}{
		{model.RuntimeUpdateUnchanged, model.OperationSucceeded, "succeeded", "Already up to date"},
		{"", model.OperationFailed, "failed", "Runtime image update failed"},
		{model.RuntimeUpdateUpdated, model.OperationSucceeded, "succeeded", "Runtime image updated"},
		{model.RuntimeUpdateRolledBack, model.OperationFailed, "failed", "Previous runtime restored"},
		{model.RuntimeUpdateRollbackFailed, model.OperationFailed, "failed", "Runtime rollback failed"},
		{"private registry output", model.OperationSucceeded, "interrupted", "Could not confirm the runtime image update"},
	} {
		response := request(f.admin, "POST", base+"/actions", runtimeUpdateBody(server.DeploymentRevision))

		var accepted model.RuntimeStatus
		if response.Code != http.StatusAccepted || json.Unmarshal(response.Body.Bytes(), &accepted) != nil || !accepted.Busy || accepted.State != model.RuntimeStateRunning || accepted.OperationID != status.OperationID {
			t.Fatal(response.Code, response.Body)
		}

		expectAccess(t, f.admin, "POST", base+"/actions", `{"action":"stop"}`, http.StatusConflict)
		status.Busy, status.CanUpdateRuntime = false, true
		status.RuntimeUpdateResult, status.OperationState = tc.result, tc.reported
		if tc.reported == model.OperationFailed {
			status.Error = "private registry output"
		}

		expectAccess(t, f.admin, "GET", base+"/status", "", http.StatusOK)
		details := request(f.admin, "GET", base+"/activity/operation:"+accepted.OperationID, "")

		var item repository.ServerActivityDetails
		if details.Code != http.StatusOK || json.Unmarshal(details.Body.Bytes(), &item) != nil || item.Operation == nil || string(item.Operation.State) != tc.state || !strings.Contains(item.Operation.Message, tc.message) || strings.Contains(details.Body.String(), "private registry output") || strings.Contains(details.Body.String(), server.DeploymentRevision) {
			t.Fatalf("runtime result %q was not recorded safely: %d %s", tc.result, details.Code, details.Body)
		}

		if tc.result == model.RuntimeUpdateUnchanged || tc.result == "" {
			if view := f.games.Snapshot(server.ID, server.SparkID, true, time.Now().Unix()); view == nil || view.State == nil || *view.State.Players != 4 {
				t.Fatal("uninterrupted game lost its player state", view)
			}
		}
	}
}

func TestLifecycleAPIAndDeletionReservations(t *testing.T) {
	directory := t.TempDir()

	db, err := database.Open(context.Background(), filepath.Join(directory, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	sparks := service.NewSparkService(repository.NewSparkRepository(db.ORM()), nil)
	embers := service.NewEmberService(repository.NewEmberRepository(db.ORM()))
	servers := service.NewServerService(repository.NewServerRepository(db.ORM()), embers)
	docker := &lifecycleDocker{}
	manager := runtime.New(context.Background(), filepath.Join(directory, "runtime"))
	manager.Docker = docker
	manager.Quota = lifecycleQuota{}

	manager.Ownership = func(string, string) error { return nil }

	manager.FileOwner = func(*os.File, string) error { return nil }
	defer manager.Close()

	deployment := &service.DeploymentService{Servers: servers, Sparks: sparks, Embers: embers, Remote: &agent.ConfigurationStore{Directory: filepath.Join(directory, "servers"), Runtime: manager}}
	servers.WithSparks(sparks).WithRuntimeGuard(deployment)
	activity := service.NewActivityService(repository.NewActivityRepository(db.ORM()), deployment, service.NewAuthService(repository.NewAuthRepository(db.ORM())))
	deployment.Activity = activity
	handler := authenticatedTestAPI(t, db, api.New(sparks, embers, servers).WithDeployment(deployment).WithActivity(activity))
	_, _, input := serverFixture(t, handler)

	response := request(handler, "POST", "/api/v1/servers", configJSON(t, input))
	if response.Code != http.StatusCreated {
		t.Fatal(response.Body)
	}

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}

	endpoint := "/api/v1/servers/" + server.ID

	var backupName string

	for _, action := range []string{"install", "start", "update_runtime", "stop", "update", "reinstall", "backup", "restore", "restart", "kill"} {
		body := `{"action":"` + action + `","backup":"` + backupName + `"}`
		if action == "update_runtime" {
			response = request(handler, "GET", endpoint, "")
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &server) != nil {
				t.Fatal(response.Code, response.Body)
			}
			body = runtimeUpdateBody(server.DeploymentRevision)
		}
		response = request(handler, "POST", endpoint+"/actions", body)
		if response.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", action, response.Code, response.Body)
		}

		deadline := time.Now().Add(2 * time.Second)

		for {
			response = request(handler, "GET", endpoint+"/status", "")
			if response.Code != http.StatusOK {
				t.Fatal(response.Body)
			}

			var status model.RuntimeStatus
			if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
				t.Fatal(err)
			}

			if !status.Busy {
				if status.Error != "" {
					t.Fatal(status.Error)
				}

				if action == "update_runtime" && (status.State != model.RuntimeStateRunning || status.RuntimeUpdateResult != model.RuntimeUpdateUnchanged || !status.RestartRequired) {
					t.Fatal("unchanged image disturbed the running server or applied pending settings", status)
				}

				break
			}

			if time.Now().After(deadline) {
				t.Fatal("operation timed out")
			}

			time.Sleep(5 * time.Millisecond)
		}

		if action == "start" {
			for _, installerAction := range []string{"update", "reinstall"} {
				expectAccess(t, handler, "POST", endpoint+"/actions", fmt.Sprintf(`{"action":%q}`, installerAction), http.StatusConflict)
			}

			application, err := json.Marshal(struct {
				model.ServerConfiguration
				ExpectedEmberID string `json:"expected_ember_id"`
			}{input, input.EmberID})
			if err != nil {
				t.Fatal(err)
			}

			expectAccess(t, handler, "POST", endpoint+"/ember", string(application), http.StatusConflict)

			response = request(handler, "POST", endpoint+"/files", `{"operation":"write","path":"running.txt","data":"aGVsbG8=","revision":"absent"}`)
			if response.Code != http.StatusOK {
				t.Fatalf("running file mutation: %d %s", response.Code, response.Body)
			}

			response = request(handler, "PUT", endpoint, configJSON(t, input))
			if response.Code != http.StatusOK {
				t.Fatalf("running server edit rejected: %d %s", response.Code, response.Body)
			}

			edited := input
			edited.Description = "Edited while running"
			edited.Image = input.Image
			expectAccess(t, handler, "PUT", endpoint, configJSON(t, edited), http.StatusOK)
			// A lower memory limit can be staged; the old reservation is retained.
			edited.MemoryMB = input.MemoryMB - 1
			expectAccess(t, handler, "PUT", endpoint, configJSON(t, edited), http.StatusOK)
			edited = input
			edited.CPULimit = input.CPULimit - 0.1
			expectAccess(t, handler, "PUT", endpoint, configJSON(t, edited), http.StatusOK)
			edited = input
			edited.DiskMB = input.DiskMB - 1
			expectAccess(t, handler, "PUT", endpoint, configJSON(t, edited), http.StatusOK)
			edited = input
			edited.Ports = append([]model.ServerPort(nil), input.Ports...)
			edited.Ports[0].HostPort++
			expectAccess(t, handler, "PUT", endpoint, configJSON(t, edited), http.StatusOK)
			response = request(handler, "GET", endpoint+"/status", "")

			var observed model.RuntimeStatus
			if err := json.Unmarshal(response.Body.Bytes(), &observed); err != nil || observed.State != "running" {
				t.Fatal("editing disturbed running server", response.Code, response.Body)
			}

			response = request(handler, "GET", endpoint+"/console", "")
			if response.Code != http.StatusOK {
				t.Fatalf("console: %d %s", response.Code, response.Body)
			}
		}

		if action == "stop" {
			response = request(handler, "PUT", endpoint, configJSON(t, input))
			if response.Code != http.StatusOK {
				t.Fatalf("stopped server edit failed: %d %s", response.Code, response.Body)
			}
		}

		if action == "backup" {
			response = request(handler, "GET", endpoint+"/backups", "")

			var backups model.FileResult
			if err := json.Unmarshal(response.Body.Bytes(), &backups); err != nil || response.Code != http.StatusOK || len(backups.Entries) != 1 {
				t.Fatalf("backup listing: %d %s %v", response.Code, response.Body, err)
			}

			backupName = backups.Entries[0].Name

			response = request(handler, "GET", endpoint+"/backups/"+backupName, "")
			if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/gzip" || response.Body.Len() == 0 {
				t.Fatalf("backup download: %d %s", response.Code, response.Body)
			}

			large := bytes.Repeat([]byte("archive"), model.FileLimit/7+100)
			if err := os.WriteFile(filepath.Join(directory, "runtime", server.ID, "backups", "large.tar.gz"), large, 0600); err != nil {
				t.Fatal(err)
			}

			response = request(handler, "GET", endpoint+"/backups/large.tar.gz", "")
			if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), large) {
				t.Fatalf("multi-chunk backup download: %d, %d bytes", response.Code, response.Body.Len())
			}

			response = request(handler, "GET", endpoint+"/backups/missing.tar.gz", "")
			if response.Code != http.StatusNotFound {
				t.Fatalf("missing backup download: %d", response.Code)
			}

			if err := os.WriteFile(filepath.Join(directory, "runtime", server.ID, "data", "test.txt"), []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}

		if action == "restore" {
			data, err := os.ReadFile(filepath.Join(directory, "runtime", server.ID, "data", "test.txt"))
			if err != nil || string(data) != "hello" {
				t.Fatal("API restore failed", err)
			}
		}

		if action == "install" {
			response = request(handler, "POST", endpoint+"/files", `{"operation":"write","path":"test.txt","data":"aGVsbG8=","revision":"absent"}`)
			if response.Code != http.StatusOK {
				t.Fatalf("upload: %d %s", response.Code, response.Body)
			}

			response = request(handler, "GET", endpoint+"/files", "")
			if response.Code != http.StatusOK {
				t.Fatalf("list: %d %s", response.Code, response.Body)
			}

			response = request(handler, "POST", endpoint+"/files", `{"operation":"read","path":"test.txt"}`)
			if response.Code != http.StatusOK {
				t.Fatalf("read: %d %s", response.Code, response.Body)
			}

			var file model.FileResult
			if err := json.Unmarshal(response.Body.Bytes(), &file); err != nil {
				t.Fatal(err)
			}

			if file.ServerID != server.ID || string(file.Data) != "hello" {
				t.Fatal("file request changed assigned server")
			}

			response = request(handler, "POST", endpoint+"/files", `{"operation":"write","path":"test.txt","data":"aGVsbG8=","revision":"stale"}`)
			if response.Code != http.StatusConflict {
				t.Fatalf("stale edit: %d", response.Code)
			}

			response = request(handler, "POST", endpoint+"/files", `{"operation":"read","path":"../state.json"}`)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("path traversal: %d", response.Code)
			}
		}
	}

	docker.mu.Lock()
	docker.fail = true
	docker.mu.Unlock()

	input.Description = "Edited while unavailable"
	expectAccess(t, handler, "PUT", endpoint, configJSON(t, input), http.StatusOK)
	reduced := input
	reduced.MemoryMB--
	expectAccess(t, handler, "PUT", endpoint, configJSON(t, reduced), http.StatusOK)

	replaced := input
	replaced.Ports = append([]model.ServerPort(nil), input.Ports...)
	replaced.Ports[0].HostPort++
	expectAccess(t, handler, "PUT", endpoint, configJSON(t, replaced), http.StatusOK)

	response = request(handler, "DELETE", endpoint, "")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline delete: %d", response.Code)
	}

	if _, err := servers.Get(context.Background(), server.ID); err != nil {
		t.Fatal("failed cleanup removed database reservation")
	}

	input.Name = "Conflicting reservation"

	response = request(handler, "POST", "/api/v1/servers", configJSON(t, input))
	if response.Code != http.StatusConflict {
		t.Fatalf("failed cleanup released ports: %d", response.Code)
	}

	docker.mu.Lock()
	docker.fail = false
	docker.mu.Unlock()
	// The failed cleanup is an asynchronous operation; inspect its completion before retrying.
	deadline := time.Now().Add(time.Second)

	for {
		response = request(handler, "GET", endpoint+"/status", "")

		var status model.RuntimeStatus
		if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}

		if !status.Busy {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("failed cleanup did not finish")
		}

		time.Sleep(5 * time.Millisecond)
	}

	response = request(handler, "DELETE", endpoint, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", response.Code, response.Body)
	}

	response = request(handler, "POST", "/api/v1/servers", configJSON(t, input))
	if response.Code != http.StatusCreated {
		t.Fatalf("resources not released after cleanup: %d %s", response.Code, response.Body)
	}
}
