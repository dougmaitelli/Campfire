package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/locale"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

func TestServerFeaturePermissionsAndOwnerOnlyAccess(t *testing.T) {
	f := newAccessFixture(t)
	_, _, input := serverFixture(t, f.admin)
	created := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &server) != nil {
		t.Fatal(created.Code, created.Body)
	}

	endpoint := "/api/v1/servers/" + server.ID

	expectAccess(t, f.admin, "POST", endpoint+"/configuration", `{}`, http.StatusOK)

	cases := []struct {
		name                                                                      string
		grants                                                                    []model.PermissionID
		console, writeConsole, readFiles, writeFiles, deleteFiles, backups, power int
	}{
		{"power", []model.PermissionID{accessperm.ServerOperate}, 200, 403, 403, 403, 403, 403, 202},
		{"logs", []model.PermissionID{accessperm.ServerConsoleRead}, 200, 403, 403, 403, 403, 403, 403},
		{"reader", []model.PermissionID{accessperm.ServerFilesRead}, 200, 403, 200, 403, 403, 403, 202},
		{"writer", []model.PermissionID{accessperm.ServerFilesWrite}, 200, 403, 200, 200, 403, 403, 202},
		{"backup-reader", []model.PermissionID{accessperm.ServerBackupsRead}, 200, 403, 403, 403, 403, 200, 202},
		{"restore", []model.PermissionID{accessperm.ServerBackupsRestore}, 200, 403, 403, 403, 403, 200, 202},
		{"schedule-reader", []model.PermissionID{accessperm.ServerSchedulesRead}, 200, 403, 403, 403, 403, 403, 202},
		{"configurer", []model.PermissionID{accessperm.ServerConfigure}, 200, 403, 403, 403, 403, 403, 202},
		{"installer", []model.PermissionID{accessperm.ServerReinstall}, 200, 403, 403, 403, 403, 403, 202},
		{"deleter", []model.PermissionID{accessperm.ServerDelete}, 200, 403, 403, 403, 403, 403, 202},
		{"all-grants", accessperm.All(), 200, 200, 200, 200, 200, 200, 202},
	}
	for _, check := range cases {
		t.Run(check.name, func(t *testing.T) {
			user, handler := f.seededRegularUser(t, check.name)

			body, err := json.Marshal(map[string]any{"name": check.name, "scope": "server", "permissions": append([]model.PermissionID{accessperm.ServerView}, check.grants...)})
			if err != nil {
				t.Fatal(err)
			}

			response := request(f.admin, "POST", "/api/v1/roles", string(body))

			var role service.RoleView
			if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &role) != nil {
				t.Fatal(response.Code, response.Body)
			}

			expectAccess(t, f.admin, "POST", endpoint+"/access/grants", fmt.Sprintf(`{"username":%q,"access_role_id":%d}`, user.Username, role.ID), http.StatusNoContent)
			expectAccess(t, handler, "GET", endpoint+"/console", "", check.console)
			expectAccess(t, handler, "GET", endpoint+"/console/history", "", check.console)
			expectAccess(t, handler, "GET", endpoint+"/console/snippets", "", check.writeConsole)

			createSnippet := check.writeConsole
			if createSnippet == http.StatusOK {
				createSnippet = http.StatusCreated
			}

			expectAccess(t, handler, "POST", endpoint+"/console/snippets", `{"name":"Players","command":"list"}`, createSnippet)
			expectAccess(t, handler, "DELETE", endpoint+"/console/snippets/1", "", check.writeConsole)
			expectAccess(t, handler, "POST", endpoint+"/console", `{"command":"status"}`, check.writeConsole)
			expectAccess(t, handler, "GET", endpoint+"/files", "", check.readFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"search","path":"/","query":"config"}`, check.readFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"disk.usage","path":"/"}`, check.readFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"checksum","path":"/server.jar"}`, check.readFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"archive.browse","path":"/world.zip"}`, check.readFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"write","path":"config.txt","data":"dGVzdA==","revision":"absent"}`, check.writeFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"chmod","path":"config.txt","mode":384}`, check.writeFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"chmod","path":"config","mode":0,"recursive":true}`, check.writeFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"copy","path":"config.txt","destination":"copy.txt"}`, check.writeFiles)

			for _, operation := range []string{"compress.start", "compress.status", "compress.cancel"} {
				expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"`+operation+`","path":"config.txt","destination":"output.zip","compression":{"id":"12345678901234567890123456789012"}}`, check.writeFiles)
			}

			for _, operation := range []string{"extract.start", "extract.status", "extract.resolve", "extract.cancel"} {
				expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"`+operation+`","path":"input.zip","destination":"existing","extraction":{"id":"12345678901234567890123456789012"}}`, check.writeFiles)
			}

			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"delete","path":"config.txt"}`, check.deleteFiles)
			expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"delete","path":"config.txt","expected_kind":"file"}`, check.deleteFiles)
			expectAccess(t, handler, "GET", endpoint+"/backups", "", check.backups)
			expectAccess(t, handler, "POST", endpoint+"/actions", `{"action":"start"}`, check.power)
			expectAccess(t, handler, "GET", endpoint+"/access", "", http.StatusForbidden)
			response = request(handler, "GET", endpoint, "")

			var visible model.Server
			if json.Unmarshal(response.Body.Bytes(), &visible) != nil || visible.CanManageAccess {
				t.Fatal("custom role gained ownership authority", response.Body)
			}
		})
	}

	expectAccess(t, f.admin, "POST", endpoint+"/files", `{"operation":"delete","path":"config.txt","expected_kind":"unsupported"}`, http.StatusBadRequest)
	expectAccess(t, f.admin, "POST", endpoint+"/files", `{"operation":"chmod","path":"config","recursive":true}`, http.StatusBadRequest)
	expectAccess(t, f.admin, "POST", endpoint+"/files", `{"operation":"chmod","path":"config","recursive":true,"mode":null}`, http.StatusBadRequest)

	for _, invalid := range []model.PermissionID{"server.share", "server.files.permissions", "server.backups.configure"} {
		body, err := json.Marshal(map[string]any{"name": "Invalid", "scope": "server", "permissions": []model.PermissionID{accessperm.ServerView, invalid}})
		if err != nil {
			t.Fatal(err)
		}

		expectAccess(t, f.admin, "POST", "/api/v1/roles", string(body), http.StatusBadRequest)
	}

	_, limited := createTestAPIToken(t, f.admin, `["server.view","server.configure"]`)
	expectAccess(t, bearerAPI(f.panel, limited), "GET", endpoint+"/access", "", http.StatusForbidden)

	t.Run("file validation precedes operation grants", func(t *testing.T) {
		viewer := bearerAPI(f.panel, limited)
		en := locale.For(locale.English)
		invalid := en.Validation(validation.New("file.operation.invalid"))
		outside := en.Validation(validation.New("file.search.path_outside_root"))
		recursive := en.Validation(validation.New("file.operation.recursive_permissions"))
		before := f.runtime.calls.Load()

		for _, tc := range []struct{ body, want string }{
			{`{"operation":"unknown"}`, invalid},
			{`{"operation":"backup.upload.begin"}`, invalid},
			{`{"operation":"backup.read","path":"../private"}`, outside},
			{`{"operation":"copy","path":"../private"}`, outside},
			{`{"operation":"copy","path":"../private","recursive":true}`, recursive},
		} {
			response := request(viewer, "POST", endpoint+"/files", tc.body)

			var failure struct{ Error string }
			if response.Code != http.StatusBadRequest || json.Unmarshal(response.Body.Bytes(), &failure) != nil || failure.Error != tc.want {
				t.Fatalf("%s: got %d %s, want 400 %q", tc.body, response.Code, response.Body, tc.want)
			}
		}

		if f.runtime.calls.Load() != before {
			t.Fatal("invalid file request reached Spark")
		}
	})

	expectAccess(t, f.admin, "GET", endpoint+"/access", "", http.StatusOK)
}

func TestScheduleReadersCannotToggleRestarts(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	body := fmt.Sprintf(`{"server_id":%q,"name":"Nightly","action":"restart","cron_expression":"0 3 * * *","time_zone":"UTC","enabled":true}`, server.ID)
	response = request(f.admin, "POST", "/api/v1/schedules", body)

	var schedule database.Schedule
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &schedule) != nil {
		t.Fatal(response.Code, response.Body)
	}

	for _, tc := range []struct {
		name        string
		permissions string
	}{
		{"reader", `["server.schedules.read"]`},
		{"runner", `["server.schedules.run"]`},
		{"configurer", `["server.configure","server.schedules.read"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user, handler := f.seededRegularUser(t, tc.name)
			response := request(f.admin, "POST", "/api/v1/roles", fmt.Sprintf(`{"name":%q,"scope":"server","permissions":%s}`, "Schedule "+tc.name, tc.permissions))

			var role service.RoleView
			if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &role) != nil {
				t.Fatal(response.Code, response.Body)
			}

			expectAccess(t, f.admin, "POST", "/api/v1/servers/"+server.ID+"/members", fmt.Sprintf(`{"username":%q,"role_id":%d}`, user.Username, role.ID), http.StatusOK)

			response = request(handler, "GET", "/api/v1/schedules", "")

			var visible []database.Schedule
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &visible) != nil || len(visible) != 1 || visible[0].ID != schedule.ID {
				t.Fatal(response.Code, response.Body)
			}

			expectAccess(t, handler, "PATCH", "/api/v1/schedules/"+schedule.ID, `{"enabled":false}`, http.StatusForbidden)
		})
	}
}

func TestInstallationAndDeletionUseDedicatedGrants(t *testing.T) {
	f := newAccessFixture(t)
	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	endpoint := "/api/v1/servers/" + server.ID
	_, configurer := createTestAPIToken(t, f.admin, fmt.Sprintf(`[%q,%q]`, accessperm.ServerView, accessperm.ServerConfigure))
	expectAccess(t, bearerAPI(f.panel, configurer), "POST", endpoint+"/actions", `{"action":"reinstall","mode":"clean"}`, http.StatusForbidden)

	f.runtime.status = func(q model.RuntimeRequest) (model.RuntimeStatus, error) {
		return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateNotInstalled, SteamCMD: true, UpdateIncomplete: true}, nil
	}
	_, operator := createTestAPIToken(t, f.admin, fmt.Sprintf(`[%q,%q]`, accessperm.ServerView, accessperm.ServerOperate))
	power := bearerAPI(f.panel, operator)
	expectAccess(t, power, "POST", endpoint+"/actions", `{"action":"install"}`, http.StatusBadRequest)
	expectAccess(t, power, "POST", endpoint+"/actions", `{"action":"update"}`, http.StatusForbidden)
	expectAccess(t, power, "POST", endpoint+"/actions", `{"action":"update_runtime"}`, http.StatusForbidden)
	expectAccess(t, bearerAPI(f.panel, configurer), "POST", endpoint+"/actions", `{"action":"update_runtime"}`, http.StatusForbidden)
	_, installer := createTestAPIToken(t, f.admin, fmt.Sprintf(`[%q,%q]`, accessperm.ServerView, accessperm.ServerReinstall))
	handler := bearerAPI(f.panel, installer)

	expectAccess(t, f.admin, "POST", endpoint+"/configuration", `{}`, http.StatusOK)

	for _, action := range []string{`{"action":"update"}`, `{"action":"reinstall","mode":"keep"}`, `{"action":"reinstall","mode":"clean"}`} {
		expectAccess(t, handler, "POST", endpoint+"/actions", action, http.StatusAccepted)
	}

	expectAccess(t, handler, "POST", endpoint+"/actions", `{"action":"update_runtime"}`, http.StatusBadRequest)

	f.runtime.status = func(q model.RuntimeRequest) (model.RuntimeStatus, error) {
		return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateRunning, Ready: true, CanUpdateRuntime: true}, nil
	}

	expectAccess(t, handler, "POST", endpoint+"/actions", `{"action":"update_runtime"}`, http.StatusAccepted)

	expectAccess(t, handler, "PUT", endpoint, configJSON(t, input), http.StatusForbidden)
	expectAccess(t, handler, "GET", endpoint+"/files", "", http.StatusForbidden)
	expectAccess(t, handler, "POST", endpoint+"/files", `{"operation":"delete","path":"config.txt"}`, http.StatusForbidden)
	expectAccess(t, handler, "DELETE", endpoint, "", http.StatusForbidden)

	_, deletion := createTestAPIToken(t, f.admin, fmt.Sprintf(`[%q,%q]`, accessperm.ServerView, accessperm.ServerDelete))
	deleter := bearerAPI(f.panel, deletion)
	expectAccess(t, deleter, "POST", endpoint+"/actions", `{"action":"stop"}`, http.StatusAccepted)
	expectAccess(t, deleter, "GET", endpoint+"/files", "", http.StatusForbidden)
	expectAccess(t, deleter, "DELETE", endpoint, "", http.StatusNoContent)
}

func TestRestorePermissionIsIndependentOfFileAccess(t *testing.T) {
	f := newAccessFixture(t)
	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	_, scoped := createTestAPIToken(t, f.admin, `["server.view","server.operate","server.files.write","server.backups.read"]`)
	before := f.runtime.calls.Load()
	expectAccess(t, bearerAPI(f.panel, scoped), "POST", "/api/v1/servers/"+server.ID+"/actions", `{"action":"restore","backup":"snapshot.tar.gz"}`, http.StatusForbidden)

	if f.runtime.calls.Load() != before {
		t.Fatal("denied restore reached Spark")
	}

	_, restoreToken := createTestAPIToken(t, f.admin, `["server.view","server.backups.restore"]`)
	restorer := bearerAPI(f.panel, restoreToken)
	expectAccess(t, restorer, "POST", "/api/v1/servers/"+server.ID+"/actions", `{"action":"restore","backup":"snapshot.tar.gz"}`, http.StatusAccepted)
	expectAccess(t, restorer, "GET", "/api/v1/servers/"+server.ID+"/files", "", http.StatusForbidden)
	expectAccess(t, restorer, "POST", "/api/v1/servers/"+server.ID+"/files", `{"operation":"write","path":"config.txt","data":"dGVzdA==","revision":"absent"}`, http.StatusForbidden)
}
