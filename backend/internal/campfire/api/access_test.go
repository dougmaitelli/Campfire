package api_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

type accessRuntime struct {
	execute   func(context.Context, model.RuntimeRequest) (model.RuntimeStatus, error)
	configure func(model.Deployment)
	calls     atomic.Int64
	files     func(model.FileRequest) (model.FileResult, error)
	metrics   func(model.RuntimeRequest) (model.RuntimeStatus, error)
	status    func(model.RuntimeRequest) (model.RuntimeStatus, error)
	console   func(context.Context, string, func(model.ConsoleEvent) error) error
}

func (*accessRuntime) Connected(string) bool { return true }

func (d *accessRuntime) Console(ctx context.Context, _ string, id string, emit func(model.ConsoleEvent) error) error {
	d.calls.Add(1)

	if d.console != nil {
		return d.console(ctx, id, emit)
	}

	return nil
}

func (d *accessRuntime) Deploy(_ context.Context, _ string, definition model.Deployment) (model.ConfigurationReceipt, error) {
	d.calls.Add(1)

	if d.configure != nil {
		d.configure(definition)
	}

	return model.ConfigurationReceipt{ServerID: definition.ServerID, Revision: model.DeploymentHash(definition)}, nil
}
func (d *accessRuntime) Action(ctx context.Context, _ string, action model.RuntimeRequest) (model.RuntimeStatus, error) {
	d.calls.Add(1)

	if d.execute != nil {
		return d.execute(ctx, action)
	}

	if action.Action == model.ServerActionStatus && d.status != nil {
		return d.status(action)
	}

	if action.Action == "metrics" && d.metrics != nil {
		return d.metrics(action)
	}

	if action.Action == "delete" {
		return model.RuntimeStatus{ServerID: action.ServerID, State: "deleted"}, nil
	}

	return model.RuntimeStatus{ServerID: action.ServerID, State: "not_installed"}, nil
}
func (d *accessRuntime) Files(_ context.Context, _ string, input model.FileRequest) (model.FileResult, error) {
	d.calls.Add(1)

	if d.files != nil {
		return d.files(input)
	}

	return model.FileResult{ServerID: input.ServerID, Path: input.Path, Entries: []model.FileEntry{}}, nil
}

type accessFixture struct {
	t        *testing.T
	db       *database.Database
	auth     *service.AuthService
	admin    http.Handler
	panel    http.Handler
	runtime  *accessRuntime
	history  *service.ResourceHistoryService
	games    *service.GameIntegrationService
	statuses *service.RuntimeStatusService
}

func newAccessFixture(t *testing.T) *accessFixture {
	t.Helper()
	return newAccessFixtureWithAudit(t, false)
}

func newAccessFixtureWithAudit(t *testing.T, audit bool) *accessFixture {
	t.Helper()
	return newAccessFixtureWithServices(t, audit, nil)
}

func newAccessFixtureWithServices(t *testing.T, audit bool, configure func(*service.ServerLifecycleService, *service.ActivityService)) *accessFixture {
	t.Helper()

	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	dispatch := &accessRuntime{}
	sparks := service.NewSparkService(repository.NewSparkRepository(db.ORM()), dispatch)
	embers := service.NewEmberService(repository.NewEmberRepository(db.ORM()))
	servers := service.NewServerService(repository.NewServerRepository(db.ORM()), embers)
	deployment := &service.ServerLifecycleService{DeploymentService: service.DeploymentService{Servers: servers, Sparks: sparks, Embers: embers, Remote: dispatch}}
	servers.WithSparks(sparks).WithRuntimeGuard(deployment)
	copies := service.NewCopyService(repository.NewCopyRepository(db.ORM()), deployment)
	games := &service.GameIntegrationService{Servers: servers}
	games.Events = service.NewGameEventService(repository.NewGameEventRepository(db.ORM()))
	games.Media = service.NewGameMediaService(repository.NewGameMediaRepository(db.ORM()))
	deployment.WithGameState(games)
	history := service.NewResourceHistoryService(repository.NewResourceHistoryRepository(db.ORM()), deployment)
	deployment.History = history
	backups := service.NewBackupService(repository.NewBackupRepository(db.ORM()), deployment, nil)
	imports := service.NewBackupImports(t.TempDir(), service.BackupStagingCopies*model.DefaultUploadLimit)
	deployment.Backups = backups
	copies.Backups = backups
	backups.LibraryDirectory = imports.ArchiveDirectory()

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))
	recovery := &service.BackupRecoveryService{Sessions: imports, Backups: backups, Embers: embers, Servers: servers, Access: auth.Access()}
	panel := api.New(sparks, embers, servers).WithStatusPages(&service.StatusPageService{Store: repository.NewStatusPageRepository(db.ORM()), Lifecycle: deployment}).WithBackupImports(recovery).WithServerActivity(repository.NewServerActivityRepository(db.ORM())).WithLifecycle(deployment)
	panel.WithGameData(games.Events.Store, games.Media.Store, games.StateLabels)
	panel.WithLogAlerts(repository.NewLogAlertRepository(db.ORM()))

	deployment.ActiveCopies = copies.Store
	backups.ActiveCopies = copies.Store
	panel.WithBackups(backups).WithWorkflows(copies, nil).WithJobs(repository.NewJobRepository(db.ORM()))
	panel.WithNotifications(service.NewNotificationService(repository.NewNotificationRepository(db.ORM()), deployment, auth))

	if audit {
		activity := service.NewActivityService(repository.NewActivityRepository(db.ORM()), deployment, auth)
		if configure != nil {
			configure(deployment, activity)
		}

		panel.WithActivity(activity)
	}

	admin := authenticatedTestAPI(t, db, panel)

	return &accessFixture{t, db, auth, admin, panel.Handler(), dispatch, history, games, service.NewRuntimeStatusService(deployment)}
}

func (f *accessFixture) user(name string, role int64) (database.User, http.Handler) {
	f.t.Helper()

	response := request(f.admin, "POST", "/api/v1/users", fmt.Sprintf(`{"username":%q,"email":%q,"password":%q,"role_id":%d}`, name, name+"@example.test", testAdminPassword, role))
	if response.Code != http.StatusCreated {
		f.t.Fatal(response.Code, response.Body)
	}

	if strings.Contains(response.Body.String(), "password_hash") || strings.Contains(response.Body.String(), "pbkdf2") {
		f.t.Fatal("credential material exposed")
	}

	var user database.User
	if err := json.Unmarshal(response.Body.Bytes(), &user); err != nil {
		f.t.Fatal(err)
	}

	session, token, err := f.auth.Login(context.Background(), name, testAdminPassword, "")
	if err != nil {
		f.t.Fatal(err)
	}

	return user, f.browser(token, session.CSRF)
}

// seededRegularUser is for permission checks only. Use f.user for account
// creation, credentials, login or their audit events.
func (f *accessFixture) seededRegularUser(t *testing.T, name string) (database.User, http.Handler) {
	t.Helper()

	store := repository.NewAuthRepository(f.db.ORM())
	email := name + "@example.test"
	user := database.User{Username: name, Email: email, OIDCLinkEmail: &email, RoleID: database.UserRole, CredentialVersion: 1}

	if err := store.Access().CreateUser(t.Context(), &user); err != nil {
		t.Fatal(err)
	}

	// Match the browser token format so every request goes through auth.Session.
	randomToken := func() string {
		var raw [32]byte

		_, _ = rand.Read(raw[:])

		return base64.RawURLEncoding.EncodeToString(raw[:])
	}
	token := randomToken()
	now := time.Now()
	session := database.UserSession{
		Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(token))), CSRF: randomToken(),
		UserID: user.ID, CredentialVersion: user.CredentialVersion,
		CreatedAt: now.Unix(), LastSeenAt: now.Unix(), ExpiresAt: now.Add(limits.SessionLifetime).Unix(),
	}

	if err := store.CreateSession(t.Context(), session, "", now); err != nil {
		t.Fatal(err)
	}

	return user, f.browser(token, session.CSRF)
}

func (f *accessFixture) browser(token, csrf string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "campfire_session", Value: token})
		r.Header.Set("X-CSRF-Token", csrf)
		f.panel.ServeHTTP(w, r)
	})
}

func expectAccess(t *testing.T, handler http.Handler, method, path, body string, code int) {
	t.Helper()

	response := request(handler, method, path, body)
	if response.Code != code {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, response.Code, code, response.Body)
	}
}

func TestUserEmailProfile(t *testing.T) {
	f := newAccessFixture(t)
	user, regular := f.user("email-user", database.UserRole)
	path := fmt.Sprintf("/api/v1/users/%d", user.ID)

	for _, email := range []string{"  Jane@example.com  ", "other@example.com"} {
		body := fmt.Sprintf(`{"email":%q,"role_id":%d}`, email, database.UserRole)

		response := request(f.admin, "PUT", path, body)
		if response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body)
		}

		var saved database.User
		if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil {
			t.Fatal(err)
		}

		if saved.Email != strings.TrimSpace(email) {
			t.Fatal("email not saved", saved.Email)
		}

		if response := request(regular, "GET", "/api/v1/auth/session", ""); response.Code != http.StatusOK {
			t.Fatal("email edit revoked the session", response.Code)
		}
	}

	for _, email := range []string{"", "invalid", "Jane <jane@example.com>", "jane\n@example.com", strings.Repeat("a", 250) + "@example.com"} {
		body := fmt.Sprintf(`{"email":%q,"role_id":%d}`, email, database.UserRole)
		expectAccess(t, f.admin, "PUT", path, body, http.StatusBadRequest)
	}

	body := fmt.Sprintf(`{"username":"email-created","email":"new@example.com","password":%q,"role_id":%d}`, testAdminPassword, database.UserRole)
	expectAccess(t, f.admin, "POST", "/api/v1/users", fmt.Sprintf(`{"username":"missing-email","password":%q,"role_id":%d}`, testAdminPassword, database.UserRole), http.StatusBadRequest)

	response := request(f.admin, "POST", "/api/v1/users", body)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	var created database.User
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	if created.Email != "new@example.com" {
		t.Fatal("create discarded email", created.Email)
	}

	body = fmt.Sprintf(`{"name":"New Name","role_id":%d}`, database.UserRole)

	response = request(f.admin, "PUT", fmt.Sprintf("/api/v1/users/%d", created.ID), body)
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body)
	}

	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	if created.Email != "new@example.com" {
		t.Fatal("omitted email was cleared", created.Email)
	}
}

func TestUserDisplayNames(t *testing.T) {
	f := newAccessFixture(t)
	user, regular := f.user("named-user", database.UserRole)
	path := fmt.Sprintf("/api/v1/users/%d", user.ID)

	for _, name := range []string{"  Jane Doe  ", ""} {
		body := fmt.Sprintf(`{"name":%q,"role_id":%d}`, name, database.UserRole)
		expectAccess(t, f.admin, "PUT", path, body, http.StatusOK)

		response := request(regular, "GET", "/api/v1/auth/session", "")
		if response.Code != http.StatusOK {
			t.Fatal("name edit revoked the session", response.Code)
		}

		var state struct {
			Name     string `json:"name"`
			Username string `json:"username"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}

		if state.Name != strings.TrimSpace(name) || state.Username != user.Username {
			t.Fatal("session did not expose the updated name", state)
		}
	}

	for _, name := range []string{strings.Repeat("x", 101), "bad\nname"} {
		body := fmt.Sprintf(`{"name":%q,"role_id":%d}`, name, database.UserRole)
		expectAccess(t, f.admin, "PUT", path, body, http.StatusBadRequest)
	}

	body := fmt.Sprintf(`{"username":"with-name","name":"John Smith","email":"john@example.test","password":%q,"role_id":%d}`, testAdminPassword, database.UserRole)

	response := request(f.admin, "POST", "/api/v1/users", body)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	var created database.User
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil || created.Name != "John Smith" {
		t.Fatal("name not persisted on creation", created, err)
	}
}

func TestRememberedAdminUserCredentials(t *testing.T) {
	f := newAccessFixture(t)

	session, raw, err := f.auth.Login(t.Context(), "admin", testAdminPassword, "", service.LoginOptions{StaySignedIn: true})
	if err != nil {
		t.Fatal(err)
	}

	remembered := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "campfire_session", Value: raw})
		r.Header.Set("X-CSRF-Token", session.CSRF)
		f.panel.ServeHTTP(w, r)
	})

	const users = "/api/v1/users"

	create := fmt.Sprintf(`{"username":"managed","password":%q,"email":"managed@example.test","role_id":%d}`, testAdminPassword, database.UserRole)
	response := request(remembered, "POST", users, create)

	var user database.User
	if err := json.Unmarshal(response.Body.Bytes(), &user); err != nil || response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body, err)
	}

	path := fmt.Sprintf("%s/%d", users, user.ID)
	reset := `{"password":"a new managed account password A1!"}`
	expectAccess(t, remembered, "PATCH", path, reset, http.StatusOK)

	_, managed, err := f.auth.Login(t.Context(), user.Username, "a new managed account password A1!", "")
	if err != nil {
		t.Fatal("fresh password reset did not take effect", err)
	}

	if err := f.db.ORM().Model(&database.UserSession{}).Where("user_id = ?", session.UserID).Update("created_at", time.Now().Add(-limits.RecentAuthenticationWindow).Unix()).Error; err != nil {
		t.Fatal(err)
	}

	createAdmin := fmt.Sprintf(`{"username":"new-admin","password":%q,"email":"new-admin@example.test","role_id":%d}`, testAdminPassword, database.AdminRole)
	promote := fmt.Sprintf(`{"role_id":%d}`, database.AdminRole)
	self := fmt.Sprintf("%s/%d", users, session.UserID)

	for _, edit := range []struct{ method, path, body string }{
		{"POST", users, createAdmin},
		{"PATCH", self, reset},
		{"PATCH", self, `{"email":"other@example.test"}`},
		{"PUT", path, fmt.Sprintf(`{"role_id":%d,"password":%q}`, user.RoleID, testAdminPassword)},
		{"PATCH", path, `{"email":"other@example.test","name":"Rejected"}`},
		{"PATCH", path, promote},
		{"PATCH", path, `{"disabled":true}`},
	} {
		response := request(remembered, edit.method, edit.path, edit.body)
		if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "auth.recent_authentication_required") {
			t.Fatalf("%s %s: expected sign-in instruction, got %d %s", edit.method, edit.path, response.Code, response.Body)
		}
	}

	store := repository.NewAccessRepository(f.db.ORM())

	saved, err := store.User(t.Context(), user.ID)
	if err != nil || saved.Name != user.Name || saved.OIDCLinkEmail == nil || *saved.OIDCLinkEmail != user.Email {
		t.Fatal("rejected update changed the profile or OIDC link", err)
	}

	form := fmt.Sprintf(`{"role_id":%d,"disabled":false,"email":" managed@EXAMPLE.test ","name":"Renamed","password":""}`, user.RoleID)
	expectAccess(t, remembered, "PUT", path, form, http.StatusOK)

	live, _, err := f.auth.Session(t.Context(), managed)
	if err != nil || live.User.Name != "Renamed" || live.User.RoleID != user.RoleID {
		t.Fatal("display edit failed or a rejected edit revoked the user's session", err)
	}

	// An equally old standard browser and an authorized API token still work.
	expectAccess(t, f.admin, "PATCH", path, promote, http.StatusOK)
	_, secret := createTestAPIToken(t, f.admin, `["users.manage"]`)
	expectAccess(t, bearerAPI(f.panel, secret), "POST", users, createAdmin, http.StatusCreated)
}

func TestAdminUserPatchPreservesOmittedFields(t *testing.T) {
	f := newAccessFixture(t)
	user, regular := f.user("patched", database.UserRole)
	path := fmt.Sprintf("/api/v1/users/%d", user.ID)
	expectAccess(t, regular, "PATCH", path, `{"name":"unauthorized"}`, http.StatusForbidden)
	expectAccess(t, f.admin, "PATCH", path, `{"disabled":true,"email":"new@example.test"}`, http.StatusOK)
	response := request(f.admin, "PATCH", path, `{"name":"Renamed"}`)

	var updated database.User
	if err := json.Unmarshal(response.Body.Bytes(), &updated); err != nil || response.Code != http.StatusOK || updated.Name != "Renamed" || !updated.Disabled || updated.RoleID != user.RoleID || updated.Email != "new@example.test" {
		t.Fatal(response.Code, updated, err)
	}

	if err := f.db.ORM().Take(&updated, user.ID).Error; err != nil || updated.OIDCLinkEmail == nil || *updated.OIDCLinkEmail != updated.Email {
		t.Fatal("unrelated edit changed OIDC link eligibility", err)
	}

	expectAccess(t, f.admin, "PATCH", path, `{"email":""}`, http.StatusBadRequest)
	expectAccess(t, f.admin, "PATCH", path, `{"disabled":false,"name":""}`, http.StatusOK)

	if err := f.db.ORM().Take(&updated, user.ID).Error; err != nil || updated.Disabled || updated.Name != "" || updated.Email != "new@example.test" {
		t.Fatal("explicit false or empty value lost", updated, err)
	}

	expectAccess(t, f.admin, "PATCH", "/api/v1/users/1", `{"disabled":true}`, http.StatusConflict)
}

func TestSparkTransferRequiresPlatformPermissions(t *testing.T) {
	fixture := newAccessFixture(t)

	_, regular := fixture.user("regular", 3)
	for _, route := range []struct{ method, path string }{
		{"POST", "/api/v1/servers/example/transfers"},
		{"DELETE", "/api/v1/sparks/example"},
	} {
		expectAccess(t, regular, route.method, route.path, "{}", http.StatusForbidden)
	}

	expectAccess(t, fixture.admin, "POST", "/api/v1/servers/example/transfers", "{}", http.StatusServiceUnavailable)
}

func TestServerAuthorizationOwnershipAndRevocation(t *testing.T) {
	f := newAccessFixture(t)
	op, operator := f.user("operator", database.UserRole)
	creator, owner := f.user("creator", database.CreatorRole)
	node, _, input := serverFixture(t, f.admin)
	input.Name = "Owned game"

	forged, err := json.Marshal(struct {
		model.ServerConfiguration
		OwnerUserID int64 `json:"owner_user_id"`
	}{input, 1})
	if err != nil {
		t.Fatal(err)
	}

	expectAccess(t, owner, "POST", "/api/v1/servers", string(forged), http.StatusForbidden)
	expectAccess(t, owner, "POST", "/api/v1/servers", configJSON(t, input), http.StatusForbidden)
	expectAccess(t, f.admin, "PUT", "/api/v1/sparks/"+node.ID+"/roles", `{"role_ids":[2]}`, http.StatusOK)

	response := request(owner, "POST", "/api/v1/servers", configJSON(t, input))
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}

	if server.OwnerUserID != creator.ID {
		t.Fatal("creator did not become the owner")
	}

	endpoint := "/api/v1/servers/" + server.ID
	blocked := []struct{ method, suffix, body string }{
		{"GET", "", ""}, {"PUT", "", configJSON(t, input)}, {"DELETE", "", ""},
		{"POST", "/configuration", "{}"}, {"POST", "/actions", `{"action":"start"}`}, {"GET", "/status", ""},
		{"GET", "/console", ""}, {"POST", "/console", `{"command":"secret"}`},
		{"GET", "/console/stream", ""},
		{"GET", "/files", ""}, {"POST", "/files", `{"operation":"delete","path":"world"}`},
		{"GET", "/backups", ""}, {"GET", "/backups/backup.tar.gz", ""},
		{"GET", "/editor", ""}, {"GET", "/access", ""}, {"POST", "/members", `{"username":"admin"}`},
		{"DELETE", "/members/1", ""},
	}
	before := f.runtime.calls.Load()

	for _, check := range blocked {
		expectAccess(t, operator, check.method, endpoint+check.suffix, check.body, http.StatusNotFound)
	}

	if f.runtime.calls.Load() != before {
		t.Fatal("denied requests reached the runtime")
	}

	if response := request(operator, "GET", "/api/v1/servers", ""); response.Body.String() != "[]\n" {
		t.Fatal("unrelated server leaked", response.Body)
	}

	expectAccess(t, owner, "POST", endpoint+"/members", `{"username":"operator","role_id":1}`, http.StatusBadRequest)
	expectAccess(t, owner, "POST", endpoint+"/members", `{"username":"operator","role_id":5}`, http.StatusOK)
	expectAccess(t, operator, "GET", endpoint, "", http.StatusOK)
	expectAccess(t, operator, "POST", endpoint+"/configuration", `{}`, http.StatusOK)
	expectAccess(t, operator, "POST", endpoint+"/actions", `{"action":"start"}`, http.StatusAccepted)
	expectAccess(t, operator, "GET", endpoint+"/files", "", http.StatusOK)

	for _, check := range []struct{ method, suffix string }{{"PUT", ""}, {"DELETE", ""}, {"GET", "/editor"}, {"GET", "/access"}, {"POST", "/members"}} {
		expectAccess(t, operator, check.method, endpoint+check.suffix, "{}", http.StatusForbidden)
	}

	input.Description = "Owner edit"
	expectAccess(t, owner, "PUT", endpoint, configJSON(t, input), http.StatusOK)
	expectAccess(t, owner, "GET", endpoint+"/editor", "", http.StatusOK)
	expectAccess(t, f.admin, "PUT", "/api/v1/sparks/"+node.ID+"/roles", `{"role_ids":[]}`, http.StatusOK)
	expectAccess(t, owner, "PUT", endpoint, configJSON(t, input), http.StatusOK)
	expectAccess(t, owner, "DELETE", endpoint+"/members/"+fmt.Sprint(op.ID), "", http.StatusNoContent)

	for _, check := range blocked {
		expectAccess(t, operator, check.method, endpoint+check.suffix, check.body, http.StatusNotFound)
	}

	expectAccess(t, owner, "PUT", endpoint+"/owner", fmt.Sprintf(`{"user_id":%d}`, op.ID), http.StatusForbidden)
	expectAccess(t, f.admin, "PUT", endpoint+"/owner", fmt.Sprintf(`{"user_id":%d}`, op.ID), http.StatusOK)
	expectAccess(t, owner, "GET", endpoint, "", http.StatusNotFound)
	expectAccess(t, operator, "PUT", endpoint, configJSON(t, input), http.StatusOK)
	expectAccess(t, f.admin, "DELETE", "/api/v1/users/"+fmt.Sprint(op.ID), "", http.StatusConflict)
	expectAccess(t, f.admin, "PUT", "/api/v1/users/"+fmt.Sprint(op.ID), `{"role_id":3,"disabled":true}`, http.StatusOK)
	expectAccess(t, operator, "GET", endpoint, "", http.StatusUnauthorized)
	expectAccess(t, f.admin, "GET", endpoint, "", http.StatusOK)
}

func TestCreationAccessOptionsRespectRoleGrantPermissions(t *testing.T) {
	f := newAccessFixture(t)
	_, creator := f.user("access-creator", database.CreatorRole)

	response := request(f.admin, "POST", "/api/v1/roles", `{"name":"Access helper","scope":"server","permissions":["server.view","server.files.read"]}`)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	for _, check := range []struct {
		name    string
		handler http.Handler
		custom  bool
	}{{"administrator", f.admin, true}, {"creator", creator, true}} {
		t.Run(check.name, func(t *testing.T) {
			response := request(check.handler, "GET", "/api/v1/provisioning/access", "")
			if response.Code != http.StatusOK {
				t.Fatal(response.Code, response.Body)
			}

			var options struct {
				Owner   *database.User     `json:"owner"`
				Members []json.RawMessage  `json:"members"`
				Roles   []service.RoleView `json:"roles"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &options); err != nil {
				t.Fatal(err)
			}

			if options.Owner != nil || len(options.Members) != 0 || len(options.Roles) == 0 {
				t.Fatal("creation options exposed unrelated account access", response.Body)
			}

			foundCustom := false

			for _, role := range options.Roles {
				if role.Scope != "server" || role.ID == database.OwnerRole || !check.custom && role.ID != database.OperatorRole {
					t.Fatal("unassignable role exposed", role)
				}

				foundCustom = foundCustom || role.Name == "Access helper"
			}

			if foundCustom != check.custom {
				t.Fatal("custom role visibility does not match grant permissions")
			}
		})
	}
}

func TestPlatformRoleBoundariesAndLiveServerRoleChanges(t *testing.T) {
	f := newAccessFixture(t)

	expectAccess(t, f.admin, "PUT", "/api/v1/users/1", `{"role_id":1,"disabled":false}`, http.StatusOK)
	expectAccess(t, f.admin, "GET", "/api/v1/users", "", http.StatusOK)

	user, handler := f.user("member", database.UserRole)
	for _, check := range []struct{ method, path string }{
		{"GET", "/sparks/update-status"}, {"POST", "/sparks/node/update"},
		{"POST", "/sparks/node/prune"},
		{"GET", "/sparks"}, {"POST", "/sparks"}, {"GET", "/sparks/node"}, {"PATCH", "/sparks/node"}, {"POST", "/sparks/node/enrollment"}, {"GET", "/sparks/node/roles"}, {"PUT", "/sparks/node/roles"},
		{"GET", "/users"}, {"POST", "/users"}, {"PUT", "/users/1"}, {"DELETE", "/users/1"},
		{"GET", "/roles"}, {"POST", "/roles"}, {"PUT", "/roles/1"}, {"DELETE", "/roles/1"},
		{"GET", "/embers"}, {"POST", "/embers"}, {"POST", "/embers/preview"}, {"POST", "/embers/preview-url"}, {"GET", "/provisioning"}, {"GET", "/provisioning/access"}, {"POST", "/servers"},
	} {
		expectAccess(t, handler, check.method, "/api/v1"+check.path, "{}", http.StatusForbidden)
	}

	expectAccess(t, f.admin, "PUT", "/api/v1/users/1", `{"role_id":3}`, http.StatusConflict)
	expectAccess(t, f.admin, "PUT", "/api/v1/users/1", `{"role_id":1,"disabled":true}`, http.StatusConflict)
	expectAccess(t, f.admin, "DELETE", "/api/v1/users/1", "", http.StatusConflict)
	expectAccess(t, f.admin, "PUT", "/api/v1/roles/1", `{"name":"Fake admin","scope":"platform","permissions":[]}`, http.StatusForbidden)
	expectAccess(t, f.admin, "POST", "/api/v1/roles", `{"name":"Escalation","scope":"platform","permissions":["sparks.manage"]}`, http.StatusBadRequest)
	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}

	response = request(f.admin, "POST", "/api/v1/roles", `{"name":"Helper","scope":"server","permissions":["server.view","server.operate"]}`)
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	var role service.RoleView
	if err := json.Unmarshal(response.Body.Bytes(), &role); err != nil {
		t.Fatal(err)
	}

	endpoint := "/api/v1/servers/" + server.ID
	expectAccess(t, f.admin, "POST", endpoint+"/members", fmt.Sprintf(`{"username":"member","role_id":%d}`, role.ID), http.StatusOK)
	expectAccess(t, f.admin, "POST", endpoint+"/configuration", `{}`, http.StatusOK)
	expectAccess(t, handler, "POST", endpoint+"/actions", `{"action":"start"}`, http.StatusAccepted)
	expectAccess(t, f.admin, "PUT", "/api/v1/roles/"+fmt.Sprint(role.ID), `{"name":"Helper","scope":"server","permissions":["server.view"]}`, http.StatusOK)
	expectAccess(t, handler, "GET", endpoint, "", http.StatusOK)
	expectAccess(t, handler, "POST", endpoint+"/actions", `{"action":"start"}`, http.StatusForbidden)
	expectAccess(t, f.admin, "DELETE", "/api/v1/roles/"+fmt.Sprint(role.ID), "", http.StatusConflict)
	expectAccess(t, f.admin, "DELETE", endpoint+"/members/"+fmt.Sprint(user.ID), "", http.StatusNoContent)
	expectAccess(t, handler, "GET", endpoint, "", http.StatusNotFound)
	expectAccess(t, f.admin, "DELETE", "/api/v1/roles/"+fmt.Sprint(role.ID), "", http.StatusNoContent)
}

func TestBackupDownloadStopsAfterServerAccessRevocation(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)
	user, handler := f.user("downloader", database.UserRole)
	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}

	endpoint := "/api/v1/servers/" + server.ID
	expectAccess(t, f.admin, "POST", endpoint+"/members", `{"username":"downloader"}`, http.StatusOK)
	f.runtime.files = func(input model.FileRequest) (model.FileResult, error) {
		if input.Offset > 0 {
			if err := f.auth.Access().RemoveMember(context.Background(), server.ID, user.ID); err != nil {
				t.Fatal(err)
			}
		}

		return model.FileResult{ServerID: input.ServerID, Data: []byte{1}, Size: 2}, nil
	}

	response = request(handler, "GET", endpoint+"/backups/game.tar.gz", "")
	if response.Header().Get("Content-Length") != "2" || response.Body.Len() != 1 {
		t.Fatal("download continued after access was revoked", response.Body.Len())
	}

	assertAuditOutcome(t, f, "server.backup.download", audit.Interrupted, "server:"+server.ID)
}
