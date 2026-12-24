package api_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"
)

func testLoginIssuer(t *testing.T) string {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := "http://" + r.Host

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	}))
	t.Cleanup(server.Close)

	return server.URL
}

func checkOIDCChoice(t *testing.T, response *httptest.ResponseRecorder, linked, autoLink bool) {
	t.Helper()

	var state struct {
		Providers []map[string]any `json:"login_providers"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &state) != nil || len(state.Providers) != 1 {
		t.Fatal("expected one login provider", response.Code)
	}

	want := map[string]any{"id": "oidc", "name": "OpenID Connect", "linked": linked, "auto_link_email": autoLink}
	if !maps.Equal(state.Providers[0], want) {
		t.Fatal("incorrect provider metadata")
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"oidc_enabled", "oidc_linked", "oidc_auto_link_email"} {
		if _, ok := fields[key]; ok {
			t.Fatalf("obsolete session field %s", key)
		}
	}
}

func TestOIDCDisabledLocalLoginAllowsInitialSetup(t *testing.T) {
	ctx := context.Background()
	auth, _, token := authFixture(t, "")

	issuer := testLoginIssuer(t)

	err := auth.ConfigureLoginProviders(ctx, service.OIDCConfig{Issuer: issuer, ClientID: "campfire", PublicURL: "https://panel.example.com", DisableLocal: true, AutoLinkEmail: true})
	if err != nil {
		t.Fatal(err)
	}

	handler := api.New(nil, nil, nil).WithAuthentication(auth, testOrigin(t, "")).Handler()

	response := request(handler, "GET", "/api/v1/auth/session", "")
	if !strings.Contains(response.Body.String(), `"setup_required":true`) || !strings.Contains(response.Body.String(), `"local_login":true`) {
		t.Fatal("initial setup unavailable", response.Code, response.Body)
	}

	checkOIDCChoice(t, response, false, false)

	response = request(handler, "POST", "/api/v1/auth/setup", setupBody(t, token))
	if response.Code != http.StatusOK {
		t.Fatal("initial setup rejected", response.Code, response.Body)
	}

	checkOIDCChoice(t, response, false, true)

	var state struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &state); err != nil || state.CSRF == "" {
		t.Fatal("missing CSRF token", err)
	}

	created := authRequest(handler, "POST", "/api/v1/users", `{"username":"future-user","email":"future@example.test","role_id":3}`, response.Result().Cookies()[0], state.CSRF, "")
	if created.Code != http.StatusCreated {
		t.Fatal("could not pre-provision through the admin API", created.Code, created.Body)
	}

	response = request(handler, "POST", "/api/v1/auth/login", `{"username":"admin","password":"`+testAdminPassword+`"}`)
	if response.Code != http.StatusOK {
		t.Fatal("unlinked admin cannot log in", response.Code, response.Body)
	}
}

func TestOIDCRoutesAndDisabledLocalLogin(t *testing.T) {
	ctx := context.Background()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))

	user, err := auth.Access().CreateUser(ctx, service.CreateUserInput{Username: "admin", Password: testAdminPassword, RoleID: database.AdminRole, Disabled: false, Name: "", Email: "admin@example.test"})
	if err != nil {
		t.Fatal(err)
	}

	local, raw, err := auth.Login(ctx, "admin", testAdminPassword, "", service.LoginOptions{StaySignedIn: true})
	if err != nil {
		t.Fatal(err)
	}

	issuer := testLoginIssuer(t)

	config := service.OIDCConfig{Issuer: issuer, ClientID: "campfire", PublicURL: "https://panel.example.com", DisableLocal: false}

	err = auth.ConfigureLoginProviders(ctx, config)
	if err != nil {
		t.Fatal(err)
	}

	panel := api.New(nil, nil, nil).WithAuthentication(auth, testOrigin(t, config.PublicURL))
	handler := panel.Handler()

	response := request(handler, "GET", "/api/v1/auth/session", "")
	checkOIDCChoice(t, response, false, false)

	if !strings.Contains(response.Body.String(), `"local_login":true`) {
		t.Fatal("login choices missing", response.Body)
	}

	for _, origin := range []string{"", "https://other.example", "null"} {
		response := authRequest(handler, "POST", "/api/v1/auth/oidc/start", `{"stay_signed_in":true}`, nil, "", origin)
		if response.Code != http.StatusForbidden || len(response.Result().Cookies()) != 0 {
			t.Fatal("remembered OIDC started without a panel origin", origin, response.Code)
		}
	}

	response = request(handler, "GET", "/api/v1/auth/oidc/start", "")

	target, err := url.Parse(response.Header().Get("Location"))
	if err != nil || response.Code != http.StatusFound || target.Query().Get("client_id") != "campfire" || target.Query().Get("redirect_uri") != config.PublicURL+"/api/v1/auth/oidc/callback" {
		t.Fatal("invalid OIDC redirect", response.Code, response.Header())
	}

	cookies := response.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].MaxAge != 300 {
		t.Fatal("invalid OIDC flow cookie", cookies)
	}

	response = authRequest(handler, "GET", "/api/v1/auth/oidc/callback?state=wrong&code=invalid", "", cookies[0], "", "")
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/?oidc_error=1" {
		t.Fatal("invalid callback did not return to login", response.Code)
	}

	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "campfire_session" || cookie.MaxAge != -1 {
			t.Fatal("invalid callback created a session or retained flow cookie")
		}
	}

	if response := request(handler, "POST", "/api/v1/auth/oidc/link", ""); response.Code != http.StatusUnauthorized {
		t.Fatal("anonymous account linking accepted", response.Code)
	}

	localCookie := &http.Cookie{Name: "campfire_session", Value: raw}

	response = authRequest(handler, "GET", "/api/v1/auth/session", "", localCookie, "", "")
	checkOIDCChoice(t, response, false, false)

	if response := authRequest(handler, "POST", "/api/v1/auth/oidc/link", "", localCookie, "", ""); response.Code != http.StatusForbidden {
		t.Fatal("account linking did not require CSRF", response.Code)
	}

	response = authRequest(handler, "POST", "/api/v1/auth/oidc/link", "", localCookie, local.CSRF, "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"url":`) {
		t.Fatal("authenticated linking failed", response.Code, response.Body)
	}

	if err := db.ORM().Model(&database.UserSession{}).Where("hash = ?", local.Hash).Update("created_at", time.Now().Add(-limits.RecentAuthenticationWindow).Unix()).Error; err != nil {
		t.Fatal(err)
	}

	for _, post := range []struct{ path, body string }{
		{"/api/v1/auth/oidc/link", ""},
		{"/api/v1/tokens", `{"name":"device","expires_in_days":30,"scopes":["*"]}`},
		{"/api/v1/auth/profile/ssh-keys", `{"name":"key","public_key":"ssh-ed25519 example"}`},
	} {
		response := authRequest(handler, "POST", post.path, post.body, localCookie, local.CSRF, "")
		if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "auth.recent_authentication_required") {
			t.Fatal("old remembered session could change credentials or lacked a sign-in instruction", post.path, response.Code, response.Body)
		}
	}

	if err := db.ORM().Omit("User").Create(&database.UserIdentity{Provider: database.OIDCProvider, Subject: "admin", UserID: user.ID}).Error; err != nil {
		t.Fatal(err)
	}

	response = authRequest(handler, "GET", "/api/v1/auth/session", "", localCookie, "", "")
	checkOIDCChoice(t, response, true, false)

	// An OIDC browser session must be revoked by logout, including in OIDC-only mode.
	oidcSession, oidcRaw, err := auth.Login(ctx, "admin", testAdminPassword, "")
	if err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.UserSession{}).Where("hash = ?", oidcSession.Hash).Update("provider", database.OIDCProvider).Error; err != nil {
		t.Fatal(err)
	}

	oidcSessionCookie := &http.Cookie{Name: "campfire_session", Value: oidcRaw}

	config.DisableLocal = true
	if err := auth.ConfigureLoginProviders(ctx, config); err != nil {
		t.Fatal(err)
	}

	handler = panel.WithAuthentication(auth, testOrigin(t, config.PublicURL)).Handler()

	response = request(handler, "GET", "/api/v1/auth/session", "")
	if !strings.Contains(response.Body.String(), `"local_login":false`) {
		t.Fatal("local login was advertised while disabled", response.Body)
	}

	for _, endpoint := range []string{"login", "setup"} {
		response := request(handler, "POST", "/api/v1/auth/"+endpoint, `{"username":"admin","password":"`+testAdminPassword+`"}`)
		if response.Code != http.StatusForbidden {
			t.Fatal("password endpoint usable while disabled", endpoint, response.Code)
		}
	}

	if response := authRequest(handler, "POST", "/api/v1/auth/oidc/link", "", localCookie, local.CSRF, ""); response.Code != http.StatusUnauthorized {
		t.Fatal("local session survived disabled login", response.Code)
	}

	response = authRequest(handler, "GET", "/api/v1/auth/session", "", oidcSessionCookie, "", "")
	checkOIDCChoice(t, response, true, false)

	if !strings.Contains(response.Body.String(), `"authenticated":true`) {
		t.Fatal("OIDC session unavailable", response.Code, response.Body)
	}

	response = authRequest(handler, "POST", "/api/v1/auth/logout", "", oidcSessionCookie, oidcSession.CSRF, config.PublicURL)
	if response.Code != http.StatusNoContent {
		t.Fatal("OIDC logout failed", response.Code, response.Body)
	}

	cleared := false

	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "campfire_session" && cookie.Path == "/api" && cookie.MaxAge == -1 {
			cleared = true
		}
	}

	if !cleared {
		t.Fatal("logout did not clear the session cookie")
	}
	// Even replaying the old cookie must not restore the session.
	response = authRequest(handler, "GET", "/api/v1/auth/session", "", oidcSessionCookie, "", "")
	if !strings.Contains(response.Body.String(), `"authenticated":false`) {
		t.Fatal("OIDC session survived logout", response.Code, response.Body)
	}
}
