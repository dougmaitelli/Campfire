package api_test

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"

	"gorm.io/gorm"
)

func TestPluginLoginStartBoundary(t *testing.T) {
	const (
		origin = "https://panel.example.com"
		prefix = "/api/v1/auth/plugins/example.login/"
	)

	auth, handler, setup := authFixture(t, origin)
	auth.WithLoginSource(service.PluginLogins(origin, nil))

	if err := auth.ConfigureLoginProviders(t.Context(), service.OIDCConfig{PublicURL: origin}); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		origin, body string
		status       int
	}{
		{"", `{"stay_signed_in":true}`, http.StatusForbidden},
		{"https://other.example.com", `{}`, http.StatusForbidden},
		{origin, "", http.StatusUnsupportedMediaType},
		{origin, `{"provider":"other"}`, http.StatusBadRequest},
		{origin, `{"inbox":true}`, http.StatusBadRequest},
	} {
		response := authRequest(handler, "POST", prefix+"start", test.body, nil, "", test.origin)
		if response.Code != test.status || len(response.Result().Cookies()) != 0 {
			t.Fatalf("invalid start: got %d, want %d without cookies", response.Code, test.status)
		}
	}

	for _, route := range []struct{ method, suffix string }{
		{"POST", "link"}, {"GET", "start"}, {"POST", "callback"}, {"GET", "extra/callback"},
		{"POST", "extra/start"}, {"POST", "link%2Fstart"}, {"POST", "unknown"}, {"POST", "%73tart"},
	} {
		expectAccess(t, handler, route.method, prefix+route.suffix, "", http.StatusUnauthorized)
	}

	state, cookie := readAuthResponse(t, request(handler, "POST", "/api/v1/auth/setup", setupBody(t, setup)))
	if response := authRequest(handler, "POST", prefix+"link", "", cookie, "", origin); response.Code != http.StatusForbidden {
		t.Fatal("link without CSRF", response.Code)
	}

	if response := authRequest(handler, "POST", prefix+"link", "", cookie, state.CSRF, "https://other.example.com"); response.Code != http.StatusForbidden {
		t.Fatal("cross-origin link", response.Code)
	}

	const linkBody = `{"revision":"unknown"}`

	expired := &http.Cookie{Name: cookie.Name, Value: "expired"}
	if response := authRequest(handler, "POST", prefix+"link", linkBody, expired, state.CSRF, origin); response.Code != http.StatusUnauthorized {
		t.Fatal("invalid browser session not rejected", response.Code)
	}

	for _, test := range []struct {
		body   string
		status int
	}{
		{"", http.StatusUnsupportedMediaType},
		{`{}`, http.StatusBadRequest},
		{`{"revision":"unknown","stay_signed_in":true}`, http.StatusBadRequest},
		{linkBody, http.StatusNotFound},
	} {
		response := authRequest(handler, "POST", prefix+"link", test.body, cookie, state.CSRF, origin)
		if response.Code != test.status || len(response.Result().Cookies()) != 0 {
			t.Fatalf("invalid link: got %d, want %d without cookies", response.Code, test.status)
		}
	}

	for range limits.LoginClientAttempts {
		response := authRequest(handler, "POST", prefix+"start", `{"revision":"unknown","inbox":true}`, nil, "", origin)
		if response.Code == http.StatusTooManyRequests {
			break
		}

		if response.Code != http.StatusNotFound || len(response.Result().Cookies()) != 0 {
			t.Fatal("started an unavailable login provider", response.Code)
		}
	}

	response := authRequest(handler, "POST", prefix+"link", linkBody, cookie, state.CSRF, origin)
	if response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") != "60" {
		t.Fatal("link and start did not share the login budget", response.Code)
	}

	expectAccess(t, handler, "POST", "/api/v1/auth/login", `{}`, http.StatusTooManyRequests)
}

func approvedLoginRow(issuer string) database.Plugin {
	manifest := plugins.Manifest{Schema: 1, APIVersion: 1, ID: "example.login", Name: "Club", Version: "1.0.0",
		Permissions: []string{plugins.PermissionAuthProvider}, AuthProvider: &plugins.AuthProvider{Issuer: issuer}}

	return database.Plugin{ID: manifest.ID, Manifest: manifest, State: plugins.Enabled, ApprovedBy: 1, Generation: "active",
		Settings: map[string]string{plugins.AuthClientIDKey: "campfire"}, SecretRefs: map[string]string{}}
}

func TestPluginLoginSessionOptions(t *testing.T) {
	ctx := t.Context()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	const (
		issuer = "https://accounts.example.org"
		origin = "https://panel.example.com"
	)

	row := approvedLoginRow(issuer)
	manifest := row.Manifest

	if err := db.ORM().Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))
	auth.WithLoginSource(service.PluginLogins(origin, nil))

	config := service.OIDCConfig{PublicURL: origin, Issuer: testLoginIssuer(t), ClientID: "native", AutoLinkEmail: true}
	if err := auth.ConfigureLoginProviders(ctx, config); err != nil {
		t.Fatal(err)
	}

	setup, err := auth.PrepareSetup(ctx)
	if err != nil {
		t.Fatal(err)
	}

	handler := api.New(nil, nil, nil).WithAuthentication(auth, testOrigin(t, origin)).Handler()

	const sessionPath = "/api/v1/auth/session"

	initial := request(handler, "GET", sessionPath, "")
	checkOIDCChoice(t, initial, false, false)

	created := request(handler, "POST", "/api/v1/auth/setup", setupBody(t, setup))

	state, cookie := readAuthResponse(t, created)
	checkOIDCChoice(t, created, false, true)

	provider := (plugins.Installation{Manifest: manifest, Settings: row.Settings}).LoginProviderID()
	if err := db.ORM().Omit("User").Create(&database.UserIdentity{Provider: provider, Subject: "admin", UserID: 1}).Error; err != nil {
		t.Fatal(err)
	}

	revision := func(browser *http.Cookie, linked bool) string {
		t.Helper()

		response := authRequest(handler, "GET", sessionPath, "", browser, "", "")

		var result struct {
			Providers []map[string]any `json:"login_providers"`
		}
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Providers) != 2 || result.Providers[0]["id"] != "oidc" || result.Providers[0]["auto_link_email"] != (browser != nil) {
			t.Fatal("missing login provider", response.Code)
		}

		rev, ok := result.Providers[1]["revision"].(string)
		if !ok || rev == "" || strings.Contains(rev, row.Generation) || strings.Contains(rev, provider) || strings.Contains(rev, row.Settings[plugins.AuthClientIDKey]) {
			t.Fatal("missing or non-opaque provider revision")
		}

		want := map[string]any{"id": manifest.ID, "name": manifest.Name, "issuer": row.Manifest.AuthProvider.Issuer, "linked": linked, "revision": rev, "auto_link_email": false}
		if !maps.Equal(result.Providers[1], want) {
			t.Fatal("incorrect public provider metadata or link state", browser != nil)
		}

		return rev
	}

	original := revision(nil, false)
	if revision(cookie, true) != original {
		t.Fatal("provider revision depended on browser identity")
	}

	rejectStale := func(rev string) {
		t.Helper()

		for _, route := range []struct{ suffix, body string }{
			{"start", `{"revision":"` + rev + `","stay_signed_in":true,"inbox":true}`},
			{"link", `{"revision":"` + rev + `"}`},
		} {
			response := authRequest(handler, "POST", "/api/v1/auth/plugins/example.login/"+route.suffix, route.body, cookie, state.CSRF, origin)
			if response.Code != http.StatusConflict || len(response.Result().Cookies()) != 0 || !strings.Contains(response.Body.String(), "plugin.conflict") {
				t.Fatalf("stale %s: got %d, want conflict without cookies", route.suffix, response.Code)
			}
		}
	}

	row.Generation = "rotated"
	if err := db.ORM().Model(&row).Update("generation", row.Generation).Error; err != nil {
		t.Fatal(err)
	}

	rotated := revision(cookie, true)
	if rotated == original {
		t.Fatal("generation change retained provider revision")
	}

	rejectStale(original)

	row.Manifest.AuthProvider.Issuer = issuer + "/another-tenant"
	if err := db.ORM().Model(&row).Select("Manifest").Updates(&row).Error; err != nil {
		t.Fatal(err)
	}

	if revision(cookie, false) == rotated {
		t.Fatal("issuer change retained provider revision")
	}

	rejectStale(rotated)

	tenant := revision(cookie, false)

	row.Manifest.AuthProvider.Issuer = "https://other.example.org"
	if err := db.ORM().Model(&row).Select("Manifest").Updates(&row).Error; err != nil {
		t.Fatal(err)
	}

	if revision(cookie, false) == tenant {
		t.Fatal("issuer host change retained provider revision")
	}

	rejectStale(tenant)

	f := &accessFixture{t: t, db: db, auth: auth, panel: handler}
	user, _ := f.seededRegularUser(t, "preview")
	_, preview := previewAs(t, f.browser(cookie.Value, state.CSRF), user.ID)

	response := request(preview, "GET", sessionPath, "")
	checkOIDCChoice(t, response, false, true)

	expectAccess(t, preview, "POST", "/api/v1/auth/plugins/example.login/link", "", http.StatusForbidden)
}

func TestPluginLoginCallbackRefusesUnboundFlow(t *testing.T) {
	f := newAccessFixtureWithAudit(t, true)

	const path = "/api/v1/auth/plugins/example.login/callback?state=wrong&code=invalid&inbox=true"

	for _, flow := range []*http.Cookie{nil, {Name: "campfire_plugin_login", Value: "invalid"}} {
		response := authRequest(f.panel, "GET", path, "", flow, "", "")
		if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/?provider_error=1" {
			t.Fatal("callback did not return to login", response.Code)
		}

		cookies := response.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != "campfire_plugin_login" || cookies[0].Path != "/api/v1/auth/plugins/example.login/callback" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].MaxAge != -1 {
			t.Fatal("callback must clear only the plugin flow cookie")
		}
	}

	var count int64
	if err := f.db.ORM().Model(&database.AuditEvent{}).Where("action = ? AND outcome = ? AND target = ? AND user_id IS NULL", "auth.oidc", audit.Failed, "plugin:example.login").Count(&count).Error; err != nil || count != 2 {
		t.Fatal("missing or misattributed failed callback audit", err)
	}

	_, token := createTestAPIToken(t, f.admin, `["*"]`)
	bearer := bearerAPI(f.panel, token)
	expectAccess(t, bearer, "GET", path, "", http.StatusForbidden)
	expectAccess(t, bearer, "POST", "/api/v1/auth/plugins/example.login/link", "", http.StatusForbidden)

	if response := authRequest(bearer, "POST", "/api/v1/auth/plugins/example.login/start", `{}`, nil, "", "http://example.com"); response.Code != http.StatusForbidden {
		t.Fatal("API token reached login start", response.Code)
	}
}

func TestPluginLoginListingFailurePreservesRecovery(t *testing.T) {
	ctx := t.Context()
	f := newAccessFixture(t)

	const origin = "https://panel.example.com"

	f.auth.WithLoginSource(service.PluginLogins(origin, nil))

	config := service.OIDCConfig{Issuer: testLoginIssuer(t), ClientID: "native", PublicURL: origin}
	if err := f.auth.ConfigureLoginProviders(ctx, config); err != nil {
		t.Fatal(err)
	}

	handler := api.New(nil, nil, nil).WithAuthentication(f.auth, testOrigin(t, origin)).Handler()

	const path = "/api/v1/auth/session"
	checkOIDCChoice(t, request(handler, "GET", path, ""), false, false)

	failure := errors.New("plugin listing unavailable")

	if err := f.db.ORM().Callback().Query().Before("gorm:query").Register("test:fail-provider-list", func(tx *gorm.DB) {
		if tx.Statement.Table == "plugins" {
			_ = tx.AddError(failure)
		}
	}); err != nil {
		t.Fatal(err)
	}

	if err := f.auth.ConfigureLoginProviders(ctx, config); !errors.Is(err, failure) {
		t.Fatal("startup must not prune sessions on a failed registry read", err)
	}

	public := request(handler, "GET", path, "")
	checkOIDCChoice(t, public, false, false)

	if !strings.Contains(public.Body.String(), `"local_login":true`) {
		t.Fatal("lost password login")
	}

	login := request(handler, "POST", "/api/v1/auth/login", `{"username":"admin","password":"`+testAdminPassword+`"}`)
	_, cookie := readAuthResponse(t, login)
	checkOIDCChoice(t, login, false, false)

	current := authRequest(handler, "GET", path, "", cookie, "", "")
	checkOIDCChoice(t, current, false, false)

	if !strings.Contains(current.Body.String(), `"authenticated":true`) {
		t.Fatal("lost local session")
	}
}

func TestPluginLoginUnknownLinkStatePreservesRecovery(t *testing.T) {
	const origin = "https://panel.example.com"

	f := newAccessFixture(t)

	row := approvedLoginRow("https://accounts.example.org")
	if err := f.db.ORM().Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	f.auth.WithLoginSource(service.PluginLogins(origin, nil))

	if err := f.auth.ConfigureLoginProviders(t.Context(), service.OIDCConfig{}); err != nil {
		t.Fatal(err)
	}

	handler := api.New(nil, nil, nil).WithAuthentication(f.auth, testOrigin(t, origin)).Handler()

	if err := f.db.ORM().Callback().Query().Before("gorm:query").Register("test:fail-link-state", func(tx *gorm.DB) {
		if tx.Statement.Table == "user_identities" {
			_ = tx.AddError(errors.New("link state unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}

	const path = "/api/v1/auth/session"

	public := request(handler, "GET", path, "")
	if public.Code != http.StatusOK || !strings.Contains(public.Body.String(), row.ID) {
		t.Fatal("signed-out discovery should not require link state")
	}

	login := request(handler, "POST", "/api/v1/auth/login", `{"username":"admin","password":"`+testAdminPassword+`"}`)
	_, cookie := readAuthResponse(t, login)

	current := authRequest(handler, "GET", path, "", cookie, "", "")
	if current.Code != http.StatusOK || !strings.Contains(current.Body.String(), `"authenticated":true`) || strings.Contains(current.Body.String(), row.ID) || strings.Contains(login.Body.String(), row.ID) {
		t.Fatal("unknown link state must hide choices without losing local access", current.Code)
	}
}

func TestLoginProviderAccountReadsAuthenticateOnce(t *testing.T) {
	f := newAccessFixture(t)

	var reads int

	if err := f.db.ORM().Callback().Query().After("gorm:query").Register("test:owner-session", func(tx *gorm.DB) {
		if tx.Statement.Table == "user_sessions" {
			reads++
		}
	}); err != nil {
		t.Fatal(err)
	}

	for _, route := range []string{"profile", "mfa", "sessions"} {
		reads = 0
		response := request(f.admin, "GET", "/api/v1/auth/"+route, "")

		want := 1
		if route == "sessions" {
			want++ // One lookup for the owner, one for the list.
		}

		if response.Code != http.StatusOK || reads != want {
			t.Errorf("%s: HTTP %d, %d session reads, want %d", route, response.Code, reads, want)
		}
	}
}
