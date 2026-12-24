package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
)

type scheduleAPIRuntime struct {
	mu       sync.Mutex
	statuses map[string]model.RuntimeStatus
	calls    int
}

func (d *scheduleAPIRuntime) Deploy(_ context.Context, _ string, input model.Deployment) (model.ConfigurationReceipt, error) {
	return model.ConfigurationReceipt{ServerID: input.ServerID, Revision: model.DeploymentHash(input)}, nil
}
func (d *scheduleAPIRuntime) Action(_ context.Context, _ string, input model.RuntimeRequest) (model.RuntimeStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.statuses == nil {
		d.statuses = make(map[string]model.RuntimeStatus)
	}

	if input.Action == "status" {
		status := d.statuses[input.ServerID]
		status.ServerID = input.ServerID
		status.State = "stopped"

		return status, nil
	}

	d.calls++
	status := model.RuntimeStatus{ServerID: input.ServerID, State: "stopped", OperationID: input.OperationID, Operation: input.Action, Logs: input.Content}
	d.statuses[input.ServerID] = status

	return status, nil
}
func (d *scheduleAPIRuntime) Files(_ context.Context, _ string, input model.FileRequest) (model.FileResult, error) {
	return model.FileResult{ServerID: input.ServerID, Path: input.Path}, nil
}

func TestSchedulePreviewUsesConfiguredClock(t *testing.T) {
	ctx := context.Background()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	activity := service.NewActivityService(repository.NewActivityRepository(db.ORM()), nil, nil)
	runAt := time.Date(2026, 10, 23, 5, 0, 0, 0, time.UTC)

	var now time.Time

	panel := api.New(nil, nil, nil).WithActivity(activity).WithClock(func() time.Time { return now })
	admin := authenticatedTestAPI(t, db, panel)

	for _, tick := range []time.Time{runAt.Add(-time.Second), runAt} {
		now = tick

		response := request(admin, "POST", "/api/v1/schedules/preview", `{"cron_expression":"0 5 * * *","time_zone":"UTC"}`)
		if response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body)
		}

		var preview struct {
			NextRuns []int64 `json:"next_runs"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}

		if len(preview.NextRuns) != 3 {
			t.Fatalf("expected three upcoming runs, got %v", preview.NextRuns)
		}

		first := runAt
		if !now.Before(runAt) {
			first = first.AddDate(0, 0, 1)
		}

		for i, got := range preview.NextRuns {
			if want := first.AddDate(0, 0, i).Unix(); got != want {
				t.Fatalf("preview at %s: run %d = %d, want %d", now, i, got, want)
			}
		}
	}
}

func reviewedSchedule(handler http.Handler, revision int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("If-Match", fmt.Sprintf(`"%d"`, revision))
		handler.ServeHTTP(w, r)
	})
}

func TestPluginSchedulesRequireOwnAdministratorSession(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	owner, ordinary := f.user("schedule-owner", database.UserRole)
	other, editor := f.user("schedule-admin", database.AdminRole)
	_, preview := previewAs(t, f.admin, other.ID)
	_, token := createTestAPIToken(t, f.admin, `["*"]`)
	bearer := bearerAPI(f.panel, token)

	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	if err := f.auth.Access().TransferOwner(t.Context(), server.ID, owner.ID); err != nil {
		t.Fatal(err)
	}

	store := repository.NewPluginRepository(f.db.ORM())

	pkg := plugins.Installation{
		Manifest: plugins.Manifest{
			ID: "example.report", Schema: 1, APIVersion: 1, Name: "Reports", Version: "1.0.0",
			Actions: []plugins.Action{
				{ID: "report", Name: "Report", Triggers: []plugins.ActionMode{plugins.ActionSchedule, plugins.ActionManual}},
				{ID: "publish", Name: "Publish", Triggers: []plugins.ActionMode{plugins.ActionSchedule, plugins.ActionManual}},
			},
		},
		Generation: "installed", State: plugins.Installed, Digest: strings.Repeat("a", 64), ModuleDigest: strings.Repeat("b", 64),
		ServerIDs: []string{server.ID}, Settings: map[string]string{}, Secrets: map[string]string{},
	}
	if err := store.Create(t.Context(), pkg); err != nil {
		t.Fatal(err)
	}

	pkg.Generation, pkg.State = "approved", plugins.Enabled
	if _, err := store.Save(t.Context(), &pkg, "installed"); err != nil {
		t.Fatal(err)
	}

	const path = "/api/v1/schedules"

	body := fmt.Sprintf(`{"server_id":%q,"name":"Daily report","action":"plugin","plugin_id":%q,"plugin_action":"report","plugin_digest":%q,"cron_expression":"0 4 * * *"}`, server.ID, pkg.Manifest.ID, pkg.Digest)
	power := fmt.Sprintf(`{"server_id":%q,"name":"Restart","action":"restart","cron_expression":"0 4 * * *"}`, server.ID)

	for _, extra := range []string{`"only_when_running":true`, `"command":"list"`, `"backup_mode":"full"`, `"backup_stop_server":true`, `"initial_backup":true`} {
		expectAccess(t, f.admin, "POST", path, strings.TrimSuffix(body, "}")+","+extra+"}", http.StatusBadRequest)
	}

	for _, key := range []string{"plugin_id", "plugin_action", "plugin_digest"} {
		expectAccess(t, f.admin, "POST", path, strings.TrimSuffix(power, "}")+`,"`+key+`":"unexpected"}`, http.StatusBadRequest)
	}

	response = request(f.admin, "POST", path, body)

	var item database.Schedule
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &item) != nil ||
		item.PluginID != pkg.Manifest.ID || item.PluginAction != "report" || item.PluginDigest != pkg.Digest || !item.PluginManual || item.BackupMode != model.BackupModeFull {
		t.Fatal("missing approved schedule target", response.Code, response.Body)
	}

	resource := path + "/" + item.ID
	stale := reviewedSchedule(f.admin, item.Revision)
	expectAccess(t, stale, "PUT", resource, power, http.StatusBadRequest)

	// Another administrator retargets the same paused schedule while the first
	// still has its old action on screen. No stale operation may assume ownership.
	replacement := strings.Replace(body, `"plugin_action":"report"`, `"plugin_action":"publish"`, 1)
	response = request(reviewedSchedule(editor, item.Revision), "PUT", resource, replacement)

	var edited database.Schedule
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &edited) != nil ||
		edited.Revision == item.Revision || edited.PluginAction != "publish" || edited.RunAsUserID != other.ID || edited.BackupMode != item.BackupMode {
		t.Fatal("action change did not advance the reviewed definition", response.Code, response.Body)
	}

	expectAccess(t, stale, "PUT", resource, body, http.StatusPreconditionFailed)
	expectAccess(t, stale, "PATCH", resource, `{"enabled":true}`, http.StatusPreconditionFailed)
	expectAccess(t, stale, "POST", resource+"/run", "", http.StatusPreconditionFailed)
	expectAccess(t, stale, "DELETE", resource, "", http.StatusPreconditionFailed)

	for _, values := range [][]string{{""}, {"*"}, {"2"}, {`W/"2"`}, {`"0"`}, {`"02"`}, {`"2","1"`}, {`"2"`, `"1"`}, {`"9223372036854775808"`}} {
		invalid := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, value := range values {
				r.Header.Add("If-Match", value)
			}

			f.admin.ServeHTTP(w, r)
		})
		expectAccess(t, invalid, "POST", resource+"/run", "", http.StatusBadRequest)
	}

	invalid := reviewedSchedule(f.admin, 0)
	expectAccess(t, invalid, "PUT", resource, body, http.StatusBadRequest)
	expectAccess(t, invalid, "PATCH", resource, `{"enabled":true}`, http.StatusBadRequest)
	expectAccess(t, invalid, "DELETE", resource, "", http.StatusBadRequest)

	response = request(reviewedSchedule(f.admin, edited.Revision), "PATCH", resource, `{"enabled":true}`)
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &item) != nil || !item.Enabled ||
		item.Revision == edited.Revision || item.PluginAction != "publish" {
		t.Fatal("toggle did not return the new revision", response.Code, response.Body)
	}

	current := reviewedSchedule(f.admin, item.Revision)
	expectAccess(t, reviewedSchedule(f.admin, edited.Revision), "POST", resource+"/run", "", http.StatusPreconditionFailed)
	expectAccess(t, f.admin, "POST", "/api/v1/servers/"+server.ID+"/actions", `{"action":"plugin"}`, http.StatusBadRequest)

	calls := f.runtime.calls.Load()
	response = request(current, "POST", resource+"/run", "")

	var run database.ScheduleRun
	if response.Code != http.StatusAccepted || json.Unmarshal(response.Body.Bytes(), &run) != nil || run.State != "running" ||
		run.Trigger != "manual" || run.PluginID != item.PluginID || run.PluginAction != item.PluginAction || run.PluginDigest != pkg.Digest || f.runtime.calls.Load() != calls {
		t.Fatal("Run now did not return the queued panel action", response.Code, response.Body)
	}

	var queued database.PluginRun
	if err := f.db.ORM().Take(&queued, "plugin_id = ?", pkg.Manifest.ID).Error; err != nil || queued.Type != "manual.publish" {
		t.Fatal("Run now did not use the manual trigger", queued, err)
	}

	history := path + "/executions?schedule_id=" + item.ID
	retry := path + "/executions/" + run.ID + "/retry"
	expectAccess(t, f.admin, "POST", retry, "", http.StatusBadRequest)

	for _, handler := range []http.Handler{ordinary, bearer, preview} {
		response = request(handler, "GET", path+"?server_id="+server.ID, "")
		if response.Code != http.StatusOK || response.Body.String() != "[]\n" {
			t.Fatal("plugin definition leaked", response.Code, response.Body)
		}

		response = request(handler, "GET", history, "")
		if response.Code != http.StatusOK || !emptyPage(response.Body.Bytes()) {
			t.Fatal("plugin history or count leaked", response.Code, response.Body)
		}

		expectAccess(t, handler, "POST", path, body, http.StatusForbidden)
		expectAccess(t, handler, "PUT", resource, body, http.StatusForbidden)
		expectAccess(t, handler, "PUT", resource, power, http.StatusForbidden)
		expectAccess(t, handler, "PATCH", resource, `{"enabled":false}`, http.StatusForbidden)
		expectAccess(t, handler, "POST", resource+"/run", "", http.StatusForbidden)
		expectAccess(t, handler, "POST", retry, "", http.StatusForbidden)
		expectAccess(t, handler, "DELETE", resource, "", http.StatusForbidden)
	}

	response = request(f.admin, "GET", path, "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), item.PluginDigest) {
		t.Fatal("administrator lost plugin definition", response.Code, response.Body)
	}

	expectAccess(t, current, "DELETE", resource, "", http.StatusNoContent)

	response = request(f.admin, "GET", history, "")

	var runs []executionHistoryItem
	if response.Code != http.StatusOK || unmarshalPageItems(response.Body.Bytes(), &runs) != nil || len(runs) != 1 || runs[0].ID != run.ID || runs[0].Trigger != "manual" {
		t.Fatal("administrator lost retained plugin history", response.Code, response.Body)
	}

	if runs[0].CanRetryOperation == nil || *runs[0].CanRetryOperation {
		t.Fatal("plugin history must deny retry", response.Body)
	}
}

func TestSchedulesExecutionAndAuditAPI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	embers := service.NewEmberService(repository.NewEmberRepository(db.ORM()))
	servers := service.NewServerService(repository.NewServerRepository(db.ORM()), embers)
	sparks := service.NewSparkService(repository.NewSparkRepository(db.ORM()), nil)
	runtime := &scheduleAPIRuntime{}
	deployment := &service.ServerLifecycleService{DeploymentService: service.DeploymentService{Servers: servers, Sparks: sparks, Embers: embers, Remote: runtime}}
	servers.WithRuntimeGuard(deployment)

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))
	activity := service.NewActivityService(repository.NewActivityRepository(db.ORM()), deployment, auth)
	deployment.Activity = activity
	panel := api.New(sparks, embers, servers).WithLifecycle(deployment).WithActivity(activity)

	admin := authenticatedTestAPI(t, db, panel)
	if err := activity.Start(ctx); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(activity.Close)
	_, _, input := serverFixture(t, admin)

	response := request(admin, "POST", "/api/v1/servers", configJSON(t, input))
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}

	if _, err := deployment.Sync(ctx, server.ID); err != nil {
		t.Fatal(err)
	}

	owner, err := auth.Access().CreateUser(ctx, service.CreateUserInput{Username: "owner", Password: testAdminPassword, RoleID: database.UserRole, Disabled: false, Name: "", Email: "owner@example.test"})
	if err != nil {
		t.Fatal(err)
	}

	operator, err := auth.Access().CreateUser(ctx, service.CreateUserInput{Username: "operator", Password: testAdminPassword, RoleID: database.UserRole, Disabled: false, Name: "", Email: "operator@example.test"})
	if err != nil {
		t.Fatal(err)
	}

	if err := auth.Access().TransferOwner(ctx, server.ID, owner.ID); err != nil {
		t.Fatal(err)
	}

	if err := auth.Access().Share(ctx, service.Principal{UserID: 1, Admin: true}, server.ID, operator.Username, database.OperatorRole); err != nil {
		t.Fatal(err)
	}

	userHandler := func(name string) http.Handler {
		session, token, err := auth.Login(ctx, name, testAdminPassword, "")
		if err != nil {
			t.Fatal(err)
		}

		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "campfire_session", Value: token})
			r.Header.Set("X-CSRF-Token", session.CSRF)
			panel.Handler().ServeHTTP(w, r)
		})
	}
	ownerHandler, operatorHandler := userHandler("owner"), userHandler("operator")

	const command = "private-scheduled-command"

	body := fmt.Sprintf(`{"server_id":%q,"name":"Nightly","action":"command","command":%q,"cron_expression":"0 3 * * *","time_zone":"UTC","enabled":true}`, server.ID, command)

	expectAccess(t, ownerHandler, "POST", "/api/v1/schedules", strings.Replace(body, `"action":"command"`, `"action":"update_runtime"`, 1), http.StatusBadRequest)

	response = request(ownerHandler, "POST", "/api/v1/schedules", body)
	if response.Code != http.StatusCreated || strings.Contains(response.Body.String(), command) {
		t.Fatal("schedule create or redaction failed", response.Code, response.Body)
	}

	var schedule database.Schedule
	if err := json.Unmarshal(response.Body.Bytes(), &schedule); err != nil {
		t.Fatal(err)
	}

	expectAccess(t, operatorHandler, "POST", "/api/v1/schedules", body, http.StatusForbidden)
	expectAccess(t, operatorHandler, "PUT", "/api/v1/schedules/"+schedule.ID, body, http.StatusForbidden)
	expectAccess(t, operatorHandler, "PATCH", "/api/v1/schedules/"+schedule.ID, `{"enabled":false}`, http.StatusForbidden)
	expectAccess(t, ownerHandler, "PATCH", "/api/v1/schedules/"+schedule.ID, `{}`, http.StatusBadRequest)

	initial := reviewedSchedule(ownerHandler, schedule.Revision)
	_, secret := createTestAPIToken(t, ownerHandler, `["*"]`)
	integration := bearerAPI(panel.Handler(), secret)
	resource := "/api/v1/schedules/" + schedule.ID

	// Integrations may operate by ID without fetching revisions between calls.
	response = request(integration, "PUT", resource, strings.Replace(body, "Nightly", "Morning", 1))
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &schedule) != nil || schedule.Name != "Morning" {
		t.Fatal("unconditional edit failed", response.Code, response.Body)
	}

	for _, enabled := range []bool{false, true} {
		response = request(integration, "PATCH", resource, fmt.Sprintf(`{"enabled":%t}`, enabled))
		if response.Code != http.StatusOK || strings.Contains(response.Body.String(), command) {
			t.Fatal("toggle failed or exposed the command", response.Code, response.Body)
		}

		saved, err := activity.Store.Schedule(ctx, schedule.ID)
		if err != nil || saved.Enabled != enabled || saved.Command != command || saved.Name != schedule.Name || saved.CronExpression != schedule.CronExpression || saved.OnlyWhenRunning != schedule.OnlyWhenRunning || saved.TimeZone != schedule.TimeZone {
			t.Fatal("toggle modified unrelated schedule settings", saved, err)
		}

		if saved.Revision == schedule.Revision {
			t.Fatal("toggle kept the old revision")
		}

		schedule = saved
	}

	expectAccess(t, operatorHandler, "POST", "/api/v1/schedules/"+schedule.ID+"/run", "", http.StatusForbidden)
	expectAccess(t, operatorHandler, "GET", "/api/v1/audit", "", http.StatusForbidden)
	expectAccess(t, initial, "POST", "/api/v1/schedules/"+schedule.ID+"/run", "", http.StatusPreconditionFailed)
	expectAccess(t, integration, "POST", resource+"/run", "", http.StatusAccepted)

	deadline := time.Now().Add(5 * time.Second)

	for {
		response = request(ownerHandler, "GET", "/api/v1/schedules/executions", "")
		if response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body)
		}

		var runs []database.ScheduleRun
		if err := unmarshalPageItems(response.Body.Bytes(), &runs); err != nil {
			t.Fatal(err)
		}

		if len(runs) == 1 && runs[0].State == "succeeded" {
			if runs[0].UserID != owner.ID || runs[0].Content != "" || runs[0].Trigger != "manual" {
				t.Fatal("execution actor or redaction failed")
			}

			break
		}

		if time.Now().After(deadline) {
			t.Fatal("schedule did not execute", response.Body)
		}

		time.Sleep(20 * time.Millisecond)
	}

	response = request(ownerHandler, "POST", "/api/v1/servers/"+server.ID+"/actions", `{"action":"start"}`)
	if response.Code != http.StatusAccepted {
		t.Fatal("tracked manual action failed", response.Code, response.Body)
	}

	response = request(ownerHandler, "GET", "/api/v1/schedules/executions", "")

	var scheduleRuns []database.ScheduleRun

	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body)
	}

	if err := unmarshalPageItems(response.Body.Bytes(), &scheduleRuns); err != nil {
		t.Fatal(err)
	}

	if len(scheduleRuns) != 1 || scheduleRuns[0].ScheduleID != schedule.ID {
		t.Fatal("schedule history included a direct operation", response.Body)
	}

	for _, selected := range []string{schedule.ID, "other-schedule"} {
		response = request(ownerHandler, "GET", "/api/v1/schedules/executions?schedule_id="+selected, "")
		if response.Code != http.StatusOK || unmarshalPageItems(response.Body.Bytes(), &scheduleRuns) != nil {
			t.Fatal("filtered history request failed", response.Code, response.Body)
		}

		if selected == schedule.ID && len(scheduleRuns) != 1 || selected != schedule.ID && len(scheduleRuns) != 0 {
			t.Fatal("history did not honor its schedule filter", response.Body)
		}
	}

	expectAccess(t, integration, "DELETE", resource, "", http.StatusNoContent)

	const password = "private-password-for-new-account A1!"
	expectAccess(t, admin, "POST", "/api/v1/users", `{"username":"created","email":"created@example.test","password":"`+password+`","role_id":3}`, http.StatusCreated)
	expectAccess(t, admin, "POST", "/api/v1/users", `{`, http.StatusBadRequest)
	expectAccess(t, ownerHandler, "POST", "/api/v1/users", `{`, http.StatusForbidden)
	expectAccess(t, ownerHandler, "POST", "/api/v1/servers/"+server.ID+"/actions", `{"action":"private-unknown-action"}`, http.StatusBadRequest)
	expectAccess(t, ownerHandler, "POST", "/api/v1/servers/"+server.ID+"/console", `{"command":"private-console-input"}`, http.StatusOK)
	expectAccess(t, ownerHandler, "POST", "/api/v1/servers/"+server.ID+"/files", `{"operation":"write","path":"secret.txt","data":"cHJpdmF0ZS1maWxl","revision":"absent"}`, http.StatusOK)
	token, tokenSecret := createTestAPIToken(t, ownerHandler, `["server.view","server.console.write"]`)
	expectAccess(t, bearerAPI(panel.Handler(), tokenSecret), "POST", "/api/v1/servers/"+server.ID+"/console", `{"command":"private-token-command"}`, http.StatusOK)
	expectAccess(t, bearerAPI(panel.Handler(), tokenSecret), "POST", "/api/v1/servers/"+server.ID+"/actions", `{"action":"reinstall"}`, http.StatusForbidden)

	_, restricted := createTestAPIToken(t, admin, `["audit.view"]`)
	for _, path := range []string{"/api/v1/schedules", "/api/v1/schedules/executions"} {
		filtered := request(bearerAPI(panel.Handler(), restricted), "GET", path, "")
		if filtered.Code != http.StatusOK || (path == "/api/v1/schedules" && filtered.Body.String() != "[]\n" || path != "/api/v1/schedules" && !emptyPage(filtered.Body.Bytes())) {
			t.Fatal("scoped token leaked activity", filtered.Code, filtered.Body)
		}
	}

	response = request(panel.Handler(), "POST", "/api/v1/auth/login", `{"username":"owner","password":"private-invalid-password"}`)
	if response.Code != http.StatusUnauthorized {
		t.Fatal("invalid login unexpectedly succeeded", response.Code)
	}

	// Inspect the complete fixture, not a random subset of same-second rows.
	response = request(admin, "GET", "/api/v1/audit?page_size=100", "")
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body)
	}

	for _, secret := range []string{command, password, tokenSecret, "private-token-command", "private-console-input", "cHJpdmF0ZS1maWxl", "private-invalid-password", "private-unknown-action", "pbkdf2"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("audit retained secret", secret)
		}
	}

	var events []database.AuditEvent
	if err := unmarshalPageItems(response.Body.Bytes(), &events); err != nil {
		t.Fatal(err)
	}

	var completed, denied, login, tokenActor bool

	userCreation := map[int]audit.Outcome{}

	var invalidServerAction, deniedReinstall bool

	for _, event := range events {
		if event.Action == "user.create" {
			userCreation[event.Status] = event.Outcome
		}

		if event.Action == "server.action" && event.Status == http.StatusBadRequest && event.Outcome == audit.Failed {
			invalidServerAction = true
		}

		if event.Action == "server.reinstall" && event.Status == http.StatusForbidden && event.Outcome == audit.Failed && event.APITokenID == token.ID {
			deniedReinstall = true
		}

		if event.Target == "server:"+server.ID && event.Outcome == "succeeded" && event.UserID != nil && *event.UserID == owner.ID && event.APITokenID == token.ID {
			tokenActor = true
		}

		if event.Action == "server.command" && event.Outcome == "succeeded" && event.UserID != nil && *event.UserID == owner.ID {
			completed = true
		}

		if event.Status == http.StatusForbidden && event.UserID != nil && *event.UserID == operator.ID {
			denied = true
		}

		if event.Action == "auth.login" && event.Outcome == "failed" {
			login = true
		}
	}

	if !completed || !denied || !login || !tokenActor {
		t.Fatal("audit missing completed, denied, login or token actor event", completed, denied, login, tokenActor)
	}

	if userCreation[http.StatusCreated] != audit.Succeeded || userCreation[http.StatusBadRequest] != audit.Failed || userCreation[http.StatusForbidden] != audit.Failed {
		t.Fatalf("user.create audit outcomes by status: %v", userCreation)
	}

	if !invalidServerAction || !deniedReinstall {
		t.Fatalf("missing server action audit: invalid=%t, denied reinstall=%t", invalidServerAction, deniedReinstall)
	}

	expectAccess(t, ownerHandler, "PUT", "/api/v1/servers/"+server.ID, configJSON(t, input), http.StatusOK)

	response = request(admin, "GET", "/api/v1/audit?page_size=100&target=server:"+server.ID, "")
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body)
	}

	if err := unmarshalPageItems(response.Body.Bytes(), &events); err != nil {
		t.Fatal(err)
	}

	var configurationEdit bool

	for _, event := range events {
		if event.Target != "server:"+server.ID {
			t.Fatal("target filter leaked another resource")
		}

		if event.Action == "server.update" {
			configurationEdit = true
		}
	}

	if !configurationEdit {
		t.Fatal("server audit filter omitted configuration edits")
	}

	activity.Close()

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	response = request(ownerHandler, "POST", "/api/v1/servers/"+server.ID+"/actions", `{"action":"restart"}`)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatal("mutation accepted with audit storage unavailable", response.Code)
	}
}
