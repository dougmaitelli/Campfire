package service

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
)

type loginTransport func(*http.Request) (*http.Response, error)

func (f loginTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// PluginBrowserFixture routes both registrations to a local signed issuer.
// Only the first registration's callback is accepted at token exchange.
func PluginBrowserFixture(t *testing.T, panel string) (*AuthService, string, func(string) string) {
	t.Helper()

	const issuer = "https://login.example.org"

	auth, db, _, _ := oidcFixture(t)
	approveLoginPlugin(t, db, "example.first")
	approveLoginPlugin(t, db, "example.second")
	p := testOIDCAt(t, issuer, panel+"/api/v1/auth/plugins/example.first/callback")
	local, _ := url.Parse(p.server.URL)

	auth.WithLoginSource(&pluginLogins{publicURL: panel, transport: loginTransport(func(req *http.Request) (*http.Response, error) {
		r := req.Clone(req.Context())
		r.URL.Scheme, r.URL.Host = local.Scheme, local.Host

		return http.DefaultTransport.RoundTrip(r)
	})})

	if err := auth.ConfigureLoginProviders(t.Context(), OIDCConfig{}); err != nil {
		t.Fatal(err)
	}

	session, raw := newUserSession(1, 1, time.Now(), false)
	if err := auth.store.CreateSession(t.Context(), session, "", time.Now()); err != nil {
		t.Fatal(err)
	}

	return auth, raw, func(target string) string {
		return p.authorize(t, target, "member", map[string]any{"iss": issuer})
	}
}

func TestPluginLoginDiscovery(t *testing.T) {
	const issuer = "https://accounts.example.org"

	item := plugins.Installation{Manifest: plugins.Manifest{ID: "example.login", AuthProvider: &plugins.AuthProvider{Issuer: issuer}}, Settings: map[string]string{plugins.AuthClientIDKey: "campfire"}}
	for _, test := range []struct{ field, value string }{
		{"authorization_endpoint", "https://other.example.org/authorize"},
		{"authorization_endpoint", issuer + "/authorize?redirect_uri=other"},
		{"token_endpoint", "http://localhost/token"},
		{"jwks_uri", "https://accounts.example.org.other.example.org/keys"},
		{"redirect", issuer + "/alternate"},
		{"oversized", ""},
	} {
		t.Run(test.field, func(t *testing.T) {
			registry := pluginLogins{publicURL: "https://panel.example.org", transport: loginTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/.well-known/openid-configuration" {
					t.Error("followed discovery redirect")
				}

				endpoints := map[string]string{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys"}
				endpoints[test.field] = test.value

				body, err := json.Marshal(endpoints)
				if err != nil {
					return nil, err
				}

				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}}
				if test.field == "redirect" {
					resp.StatusCode = http.StatusTemporaryRedirect
					resp.Header.Set("Location", test.value)
				}

				data := string(body)
				if test.field == "oversized" {
					data += strings.Repeat(" ", 1<<20)
				}

				resp.Body = io.NopCloser(strings.NewReader(data))

				return resp, nil
			})}
			if _, err := registry.discover(t.Context(), &item); err == nil {
				t.Error("accepted unsafe discovery response")
			}
		})
	}
}

func TestPluginLoginDiscoveryFailure(t *testing.T) {
	ctx := t.Context()
	auth, db, _, cfg := oidcFixture(t)
	source := &pluginLogins{publicURL: cfg.PublicURL}
	auth.WithLoginSource(source)

	if err := auth.ConfigureLoginProviders(ctx, OIDCConfig{PublicURL: cfg.PublicURL}); err != nil {
		t.Fatal(err)
	}

	m := plugins.Manifest{Schema: 1, APIVersion: 1, ID: "example.login", Name: "Club", Version: "1.0.0",
		Permissions: []string{plugins.PermissionAuthProvider}, AuthProvider: &plugins.AuthProvider{Issuer: "https://accounts.example.org"}}

	row := database.Plugin{ID: m.ID, Manifest: m, State: plugins.Enabled, ApprovedBy: 1, Generation: "active",
		Settings: map[string]string{plugins.AuthClientIDKey: cfg.ClientID}, SecretRefs: map[string]string{}}
	if err := db.ORM().Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	revision := func() string {
		t.Helper()

		options, err := auth.LoginChoices(ctx, 0, true)
		if err != nil || len(options) != 1 {
			t.Fatal("missing login option", err)
		}

		return options[0].Revision
	}

	old := revision()

	row.Settings[plugins.AuthClientIDKey] = "another-tenant"

	if err := db.ORM().Model(&row).Select("Settings").Updates(&row).Error; err != nil {
		t.Fatal(err)
	}

	current := revision()

	start := func(rev string) error {
		_, _, err := auth.StartLogin(ctx, m.ID, rev, "", LoginStartOptions{})
		return err
	}

	// A second lookup must not be able to publish a newer generation between
	// the registry read and refresh. Discovery, on the other hand, may overlap.
	registry := &auth.registry

	if err := db.ORM().Callback().Query().After("gorm:query").Register("test:login-snapshot", func(tx *gorm.DB) {
		if tx.Statement.Table == "plugins" && registry.mu.TryLock() {
			registry.mu.Unlock()
			t.Error("registry unlocked while reading the provider snapshot")
		}
	}); err != nil {
		t.Fatal(err)
	}

	calls := 0

	source.transport = loginTransport(func(*http.Request) (*http.Response, error) {
		if !registry.mu.TryLock() {
			t.Error("registry locked during discovery")
			return nil, ErrAuthentication
		}

		registry.mu.Unlock()

		calls++
		if calls == 1 {
			if err := start(current); !errors.Is(err, ErrLoginUnavailable) {
				t.Error("concurrent discovery", err)
			}
		}

		return nil, ErrAuthentication
	})

	if err := start(old); !errors.Is(err, ErrLoginChanged) || calls != 0 {
		t.Fatal("stale tenant reached discovery", err, calls)
	}

	if err := start(current); !errors.Is(err, ErrLoginUnavailable) || calls != 1 {
		t.Fatal("failed discovery", err, calls)
	}
}

func TestPluginLogin(t *testing.T) {
	const (
		issuer   = "https://accounts.example.org"
		callback = "http://localhost:8080/api/v1/auth/plugins/example.login/callback"
	)

	auth, db, builtIn, cfg := oidcFixture(t)
	ctx := WithActor(t.Context(), Principal{UserID: 1, Admin: true, RoleID: database.AdminRole})
	manager := NewPluginService(db.ORM(), t.TempDir(), nil)
	source := &pluginLogins{publicURL: cfg.PublicURL, secrets: manager.secrets}
	auth.WithLoginSource(source)

	config := OIDCConfig{PublicURL: cfg.PublicURL, DisableLocal: true}
	if err := auth.ConfigureLoginProviders(ctx, config); err != nil {
		t.Fatal(err)
	}

	m := plugins.Manifest{Schema: 1, APIVersion: 1, ID: "example.login", Name: "Club", Version: "1.0.0", Permissions: []string{plugins.PermissionAuthProvider}, AuthProvider: &plugins.AuthProvider{Issuer: issuer}}

	pkg, err := manager.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err = manager.Configure(ctx, m.ID, pkg.Revision, plugins.Config{Digest: pkg.Digest, Settings: map[string]string{plugins.AuthClientIDKey: cfg.ClientID, plugins.AuthClientSecretKey: cfg.ClientSecret}})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := auth.StartLogin(ctx, m.ID, "unapproved", "", LoginStartOptions{}); !errors.Is(err, ErrLoginNotFound) {
		t.Fatal("unapproved login")
	}

	pkg, err = manager.Enable(ctx, m.ID, pkg.Revision, plugins.Approval{Digest: pkg.Digest, Permissions: m.Permissions})
	if err != nil {
		t.Fatal(err)
	}

	available, err := auth.LoginChoices(ctx, 0, true)
	if err != nil || len(available) != 1 {
		t.Fatal("login unavailable", err)
	}

	p := testOIDCAt(t, issuer, callback)
	local, _ := url.Parse(p.server.URL)
	source.transport = loginTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "accounts.example.org" || req.URL.Path == "/userinfo" {
			t.Error("unexpected request", req.URL.Path)
			return nil, ErrAuthentication
		}

		if req.URL.Path == "/token" {
			id, secret, ok := req.BasicAuth()
			if !ok || id != cfg.ClientID || secret != cfg.ClientSecret {
				t.Error("missing client credentials")
			}
		}

		r := req.Clone(req.Context())
		r.URL.Scheme, r.URL.Host = local.Scheme, local.Host

		return http.DefaultTransport.RoundTrip(r)
	})
	start := func(link string) (string, string) {
		t.Helper()

		target, cookie, err := auth.StartLogin(ctx, m.ID, available[0].Revision, link, LoginStartOptions{Inbox: true})
		if err != nil {
			t.Fatal(err)
		}

		u, err := url.Parse(target)
		if err != nil || u.Query().Get("redirect_uri") != callback || u.Query().Get("scope") != "openid" || u.Query().Has("client_secret") {
			t.Fatal("unexpected authorization request")
		}

		return cookie, p.authorize(t, target, "club-member", map[string]any{"iss": issuer, "email_verified": true})
	}

	complete := func(cookie, state string) (BrowserLoginResult, error) {
		return auth.CompleteLogin(ctx, m.ID, cookie, state, "valid")
	}
	if _, err := complete(start("")); err == nil {
		t.Fatal("unlinked subject signed in")
	}

	session, raw := newUserSession(1, 1, time.Now(), false)
	if err := auth.store.CreateSession(ctx, session, "", time.Now()); err != nil {
		t.Fatal(err)
	}

	linked, err := complete(start(raw))
	if err != nil || linked.UserID != 1 || linked.Inbox {
		t.Fatal("link", err)
	}

	if _, _, err := auth.Session(ctx, raw); !errors.Is(err, ErrAuthentication) {
		t.Fatal("link did not rotate session")
	}

	if _, _, err := auth.StartLogin(ctx, m.ID, available[0].Revision, raw, LoginStartOptions{}); !errors.Is(err, ErrAuthentication) {
		t.Fatal("expired link session was not an authentication failure", err)
	}

	options, err := auth.LoginChoices(ctx, 1, true)
	if err != nil || len(options) != 1 || !options[0].Linked || options[0].Issuer != issuer {
		t.Fatal("link not visible", err)
	}

	cookie, state := start("")
	if _, err := auth.CompleteLogin(ctx, "another.login", cookie, state, "valid"); err == nil {
		t.Fatal("wrong provider accepted")
	}

	login, err := complete(cookie, state)
	if err != nil || login.UserID != 1 || !login.Inbox {
		t.Fatal("login", err)
	}

	if _, err := complete(cookie, state); err == nil {
		t.Fatal("replayed callback")
	}

	if err := auth.ConfigureLoginProviders(ctx, config); err != nil {
		t.Fatal(err)
	}

	if _, _, err := auth.Session(ctx, login.Token); err != nil || auth.disableLocal {
		t.Fatal("startup lost login or disabled recovery", err)
	}

	// The same subject at another provider is not the linked account. A provider
	// removal must invalidate its own pending flow without consuming the other.
	err = auth.ConfigureLoginProviders(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	choices, err := auth.LoginChoices(ctx, login.UserID, true)
	if err != nil || len(choices) != 2 || choices[0].ID != "oidc" || choices[0].Linked || choices[1].ID != m.ID || !choices[1].Linked {
		t.Fatal("native and plugin link states not listed independently", err)
	}

	pluginCookie, pluginState := start("")

	target, nativeCookie, err := auth.StartLogin(ctx, "", "", "", LoginStartOptions{})
	if err != nil {
		t.Fatal(err)
	}

	nativeState := builtIn.authorize(t, target, "club-member", map[string]any{"email": "someone@example.net"})
	if _, err := auth.CompleteLogin(ctx, "", pluginCookie, pluginState, "valid"); !errors.Is(err, ErrAuthentication) {
		t.Fatal("cross-provider callback", err)
	}

	if _, err := complete(nativeCookie, nativeState); !errors.Is(err, ErrAuthentication) {
		t.Fatal("cross-provider callback", err)
	}

	if _, err := manager.Disable(ctx, m.ID, pkg.Revision); err != nil {
		t.Fatal(err)
	}

	if _, _, err := auth.Session(ctx, login.Token); !errors.Is(err, ErrAuthentication) {
		t.Fatal("disabled provider session active", err)
	}

	if _, err := complete(pluginCookie, pluginState); err == nil {
		t.Fatal("disabled provider completed pending login")
	}

	other, err := auth.CompleteLogin(ctx, "", nativeCookie, nativeState, "valid")
	if err != nil || other.Provider != database.OIDCProvider || other.UserID == login.UserID {
		t.Fatal("independent login failed or shared a subject", err)
	}
}
