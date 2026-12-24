package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/webpush"

	"github.com/go-jose/go-jose/v4"
)

type testOIDCProvider struct {
	server      *httptest.Server
	mu          sync.Mutex
	claims      map[string]any
	profile     map[string]any
	challenge   string
	signer      jose.Signer
	beforeToken func()
}

func newTestOIDCProvider(t *testing.T) *testOIDCProvider {
	t.Helper()

	return testOIDCAt(t, "", "http://localhost:8080/api/v1/auth/oidc/callback")
}

func testOIDCAt(t *testing.T, issuer, callback string) *testOIDCProvider {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}

	p := &testOIDCProvider{signer: signer}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			origin := issuer
			if origin == "" {
				origin = p.server.URL
			}

			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token", "jwks_uri": origin + "/keys", "userinfo_endpoint": origin + "/userinfo", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/userinfo":
			p.mu.Lock()
			defer p.mu.Unlock()

			if r.Header.Get("Authorization") != "Bearer unused" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}

			profile := map[string]any{"sub": p.claims["sub"]}
			for key, value := range p.profile {
				profile[key] = value
			}

			_ = json.NewEncoder(w).Encode(profile)
		case "/keys":
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"}}})
		case "/token":
			p.mu.Lock()
			defer p.mu.Unlock()

			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}

			digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(digest[:]) != p.challenge || r.Form.Get("code") != "valid" || r.Form.Get("redirect_uri") != callback {
				http.Error(w, "invalid exchange", http.StatusBadRequest)
				return
			}

			if p.beforeToken != nil {
				p.beforeToken()
			}

			payload, err := json.Marshal(p.claims)
			if err != nil {
				t.Error(err)
				return
			}

			object, err := p.signer.Sign(payload)
			if err != nil {
				t.Error(err)
				return
			}

			token, err := object.CompactSerialize()
			if err != nil {
				t.Error(err)
				return
			}

			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "unused", "token_type": "Bearer", "id_token": token})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.server.Close)

	return p
}

func oidcFixture(t *testing.T) (*AuthService, *database.Database, *testOIDCProvider, OIDCConfig) {
	t.Helper()

	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	auth := NewAuthService(repository.NewAuthRepository(db.ORM()))
	if err := db.ORM().Omit("Role").Create(&database.User{Username: "admin", CredentialVersion: 1, RoleID: database.AdminRole}).Error; err != nil {
		t.Fatal(err)
	}

	p := newTestOIDCProvider(t)

	return auth, db, p, OIDCConfig{Issuer: p.server.URL, ClientID: "campfire", ClientSecret: "secret", PublicURL: "http://localhost:8080"}
}

func (p *testOIDCProvider) flow(t *testing.T, service *browserLogin, userID int64, subject string, changes map[string]any) (string, string) {
	t.Helper()

	var linkToken string

	if userID != 0 {
		session, raw := newUserSession(userID, 1, time.Now(), false)

		if err := service.auth.store.CreateSession(context.Background(), session, "", time.Now()); err != nil {
			t.Fatal(err)
		}

		linkToken = raw
	}

	target, cookie, err := service.Start(context.Background(), linkToken, LoginStartOptions{})
	if err != nil {
		t.Fatal(err)
	}

	return cookie, p.authorize(t, target, subject, changes)
}

func (p *testOIDCProvider) authorize(t *testing.T, target, subject string, changes map[string]any) string {
	t.Helper()

	parsed, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}

	query := parsed.Query()
	if query.Get("code_challenge_method") != "S256" || query.Get("nonce") == "" || query.Get("state") == "" || query.Get("response_type") != "code" {
		t.Fatal("missing code flow protections", query)
	}

	p.mu.Lock()
	p.challenge = query.Get("code_challenge")

	p.claims = map[string]any{"iss": p.server.URL, "sub": subject, "aud": "campfire", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": query.Get("nonce"), "preferred_username": "Admin", "email": "admin@example.com"}
	for key, value := range changes {
		p.claims[key] = value
	}
	p.mu.Unlock()

	return query.Get("state")
}

// OIDCBrowserFixture exposes the same signed test issuer to the external HTTP flow test.
func OIDCBrowserFixture(t *testing.T) (*AuthService, func(*testing.T, string, string, map[string]any) string) {
	t.Helper()
	auth, _, p, config := oidcFixture(t)

	if _, err := auth.configureLoginProviders(t.Context(), config); err != nil {
		t.Fatal(err)
	}

	return auth, p.authorize
}

func TestOIDCProvisioningLinkingAndLocalPolicy(t *testing.T) {
	ctx := context.Background()
	auth, db, p, config := oidcFixture(t)

	provider, err := auth.configureLoginProviders(ctx, config)
	if err != nil {
		t.Fatal(err)
	}

	cookie, state := p.flow(t, provider, 0, "regular-subject", map[string]any{"name": "OIDC User", "picture": "https://example.com/avatar.png"})

	session, err := provider.Complete(ctx, cookie, state, "valid")
	if err != nil {
		t.Fatal(err)
	}

	if session.User.RoleID != database.UserRole || session.UserID == 1 || session.User.PasswordHash != "" || !strings.HasPrefix(session.User.Username, "admin-") || session.Provider != database.OIDCProvider {
		t.Fatal("OIDC claims selected or elevated an existing account", session.UserID, session.User.RoleID)
	}

	if session.User.Name != "OIDC User" || session.User.Picture != "https://example.com/avatar.png" {
		t.Fatal("OIDC profile was not saved", session.User)
	}

	if _, err := provider.Complete(ctx, cookie, state, "valid"); !errors.Is(err, ErrAuthentication) {
		t.Fatal("callback replay accepted", err)
	}

	cookie, state = p.flow(t, provider, 0, "regular-subject", map[string]any{"preferred_username": "changed"})

	repeated, err := provider.Complete(ctx, cookie, state, "valid")
	if err != nil || repeated.UserID != session.UserID {
		t.Fatal("subject did not retain account", err)
	}

	if repeated.User.Name != session.User.Name || repeated.User.Picture != session.User.Picture {
		t.Fatal("missing claims cleared the saved profile", repeated.User)
	}

	config.DisableLocal = true

	fallbackAuth := NewAuthService(auth.store)
	if _, err := fallbackAuth.configureLoginProviders(ctx, config); err != nil {
		t.Fatal("unlinked admin should retain local login", err)
	}

	if enabled, err := fallbackAuth.LocalLoginEnabled(ctx); err != nil || !enabled {
		t.Fatal("local login unavailable without a linked admin", err)
	}

	cookie, state = p.flow(t, provider, 1, "regular-subject", nil)
	if _, err := provider.Complete(ctx, cookie, state, "valid"); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatal("another account's identity was reassigned", err)
	}

	cookie, state = p.flow(t, provider, 1, "admin-subject", nil)

	linked, err := provider.Complete(ctx, cookie, state, "valid")
	if err != nil || linked.UserID != 1 {
		t.Fatal("admin linking failed", err)
	}

	if enabled, err := fallbackAuth.LocalLoginEnabled(ctx); err != nil || enabled {
		t.Fatal("local login did not turn off after admin linking", err)
	}

	cookie, state = p.flow(t, provider, 1, "cancelled-link", nil)
	provider.mu.Lock()
	linkHash := provider.attempts[tokenHash(cookie)].sessionHash
	provider.mu.Unlock()

	if err := auth.store.Revoke(ctx, linkHash); err != nil {
		t.Fatal(err)
	}

	if _, err := provider.Complete(ctx, cookie, state, "valid"); !errors.Is(err, ErrAuthentication) {
		t.Fatal("link completed after its authorizing session was revoked", err)
	}

	cookie, state = p.flow(t, provider, 1, "cancelled-during-exchange", nil)
	provider.mu.Lock()
	linkHash = provider.attempts[tokenHash(cookie)].sessionHash
	provider.mu.Unlock()
	p.mu.Lock()
	p.beforeToken = func() {
		if err := auth.store.Revoke(ctx, linkHash); err != nil {
			t.Error(err)
		}
	}
	p.mu.Unlock()

	if _, err := provider.Complete(ctx, cookie, state, "valid"); !errors.Is(err, ErrAuthentication) {
		t.Fatal("link completed after logout during token exchange", err)
	}

	p.mu.Lock()
	p.beforeToken = nil
	p.mu.Unlock()

	localSession, localRaw := newUserSession(1, 1, time.Now(), false)
	if err := auth.store.CreateSession(ctx, localSession, "", time.Now()); err != nil {
		t.Fatal(err)
	}

	if _, err := auth.configureLoginProviders(ctx, config); err != nil {
		t.Fatal(err)
	}

	if _, _, err := auth.Login(ctx, "admin", "any password", ""); !errors.Is(err, ErrAuthentication) {
		t.Fatal("disabled password login accepted", err)
	}

	if _, _, err := auth.Session(ctx, localRaw); !errors.Is(err, ErrAuthentication) {
		t.Fatal("password session survived OIDC-only policy", err)
	}

	if _, _, err := auth.Session(ctx, linked.Token); err != nil {
		t.Fatal("OIDC admin lost access", err)
	}

	localOnly := NewAuthService(auth.store)
	if _, _, err := localOnly.Session(ctx, linked.Token); !errors.Is(err, ErrAuthentication) {
		t.Fatal("OIDC session accepted without its provider", err)
	}

	if _, _, err := localOnly.Session(ctx, localRaw); !errors.Is(err, ErrAuthentication) {
		t.Fatal("disallowed local session revived when passwords were reenabled", err)
	}

	if err := db.ORM().Omit("Role").Create(&database.User{Username: "local-admin", CredentialVersion: 1, RoleID: database.AdminRole}).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := auth.Access().UpdateUser(ctx, 1, new(database.UserRole), new(false), "", nil, nil); !errors.Is(err, repository.ErrLastAdmin) {
		t.Fatal("last OIDC admin could be demoted", err)
	}

	if err := auth.Access().DeleteUser(ctx, 1); !errors.Is(err, repository.ErrLastAdmin) {
		t.Fatal("last OIDC admin could be deleted", err)
	}

	if _, err := auth.Access().UpdateUser(ctx, session.UserID, new(database.UserRole), new(true), "", nil, nil); err != nil {
		t.Fatal(err)
	}

	if _, _, err := auth.Session(ctx, session.Token); !errors.Is(err, ErrAuthentication) {
		t.Fatal("disabled user's OIDC session remained valid", err)
	}

	cookie, state = p.flow(t, provider, 0, "regular-subject", nil)
	if _, err := provider.Complete(ctx, cookie, state, "valid"); !errors.Is(err, ErrAuthentication) {
		t.Fatal("disabled OIDC account signed in", err)
	}
}

func TestOIDCIssuerURLChangePreservesLinksAndSessions(t *testing.T) {
	ctx := t.Context()
	auth, _, original, config := oidcFixture(t)

	provider, err := auth.configureLoginProviders(ctx, config)
	if err != nil {
		t.Fatal(err)
	}

	cookie, state := original.flow(t, provider, 1, "admin-subject", nil)

	login, err := provider.Complete(ctx, cookie, state, "valid")
	if err != nil {
		t.Fatal(err)
	}

	moved := newTestOIDCProvider(t)
	config.Issuer, config.DisableLocal = moved.server.URL, true

	restarted := NewAuthService(auth.store)

	provider, err = restarted.configureLoginProviders(ctx, config)
	if err != nil {
		t.Fatal(err)
	}

	if local, err := restarted.LocalLoginEnabled(ctx); err != nil || local {
		t.Fatal("moving the issuer lost the linked administrator", err)
	}

	if session, _, err := restarted.Session(ctx, login.Token); err != nil || session.UserID != login.UserID {
		t.Fatal("moving the issuer invalidated an existing session", err)
	}

	cookie, state = moved.flow(t, provider, 0, "admin-subject", map[string]any{"iss": original.server.URL})
	if _, err := provider.Complete(ctx, cookie, state, "valid"); !errors.Is(err, ErrAuthentication) {
		t.Fatal("accepted a token claiming the old issuer", err)
	}

	cookie, state = moved.flow(t, provider, 0, "admin-subject", map[string]any{"email": "changed@example.com"})

	repeated, err := provider.Complete(ctx, cookie, state, "valid")
	if err != nil || repeated.UserID != login.UserID || repeated.User.RoleID != database.AdminRole {
		t.Fatal("moving the issuer did not retain the account", err)
	}
}

func TestOIDCDisableRevokesSessionsAndPushButKeepsLinks(t *testing.T) {
	ctx := t.Context()
	auth, db, issuer, config := oidcFixture(t)

	provider, err := auth.configureLoginProviders(ctx, config)
	if err != nil {
		t.Fatal(err)
	}

	cookie, state := issuer.flow(t, provider, 1, "admin-subject", nil)

	login, err := provider.Complete(ctx, cookie, state, "valid")
	if err != nil {
		t.Fatal(err)
	}

	push := repository.NewPushRepository(db.ORM())
	if err := push.Upsert(ctx, login.UserID, login.Hash, webpush.Subscription{Endpoint: "https://web.push.apple.com/device"}); err != nil {
		t.Fatal(err)
	}

	if _, err := NewAuthService(auth.store).configureLoginProviders(ctx, OIDCConfig{}); err != nil {
		t.Fatal(err)
	}

	// Check storage directly: the disabled login policy alone rejects the token.
	if _, _, err := auth.store.Session(ctx, login.Hash, time.Now()); !errors.Is(err, ErrAuthentication) {
		t.Fatal("disabling OIDC retained the browser session", err)
	}

	var devices int64
	if err := db.ORM().Model(&database.PushSubscription{}).Where("user_id = ?", login.UserID).Count(&devices).Error; err != nil || devices != 0 {
		t.Fatal("disabling OIDC retained the push subscription", devices, err)
	}

	restarted := NewAuthService(auth.store)

	provider, err = restarted.configureLoginProviders(ctx, config)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := restarted.Session(ctx, login.Token); !errors.Is(err, ErrAuthentication) {
		t.Fatal("re-enabling OIDC restored the revoked session", err)
	}

	cookie, state = issuer.flow(t, provider, 0, "admin-subject", nil)

	fresh, err := provider.Complete(ctx, cookie, state, "valid")
	if err != nil || fresh.UserID != login.UserID {
		t.Fatal("re-enabling OIDC lost the linked account", err)
	}
}

func TestOIDCLinkPreservesOriginalLifetimeAndChoice(t *testing.T) {
	auth, _, p, config := oidcFixture(t)

	provider, err := auth.configureLoginProviders(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	auth.now = func() time.Time { return now }
	for _, remembered := range []bool{false, true} {
		original, raw := newUserSession(1, 1, now.Add(-5*time.Minute), remembered)
		if err := auth.store.CreateSession(t.Context(), original, "", now); err != nil {
			t.Fatal(err)
		}

		target, cookie, err := provider.Start(t.Context(), raw, LoginStartOptions{StaySignedIn: !remembered, Inbox: true})
		if err != nil {
			t.Fatal(err)
		}

		state := p.authorize(t, target, "linked", nil)

		login, err := provider.Complete(t.Context(), cookie, state, "valid")
		if err != nil || login.Inbox || login.UserID != original.UserID || login.CreatedAt != original.CreatedAt || login.ExpiresAt != original.ExpiresAt || login.StaySignedIn != remembered {
			t.Fatal("link changed the initiating session's policy or destination", err)
		}

		if _, _, err := auth.Session(t.Context(), raw); !errors.Is(err, ErrAuthentication) {
			t.Fatal("link did not rotate its authorizing session", err)
		}
	}
}

func TestOIDCRejectsInvalidFlowsAndTokens(t *testing.T) {
	auth, _, p, config := oidcFixture(t)

	provider, err := auth.configureLoginProviders(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name                                  string
		claims                                map[string]any
		badState, badCookie, expired, badPKCE bool
	}{
		{name: "state", badState: true},
		{name: "browser binding", badCookie: true},
		{name: "expired flow", expired: true},
		{name: "PKCE", badPKCE: true},
		{name: "nonce", claims: map[string]any{"nonce": "wrong"}},
		{name: "issuer", claims: map[string]any{"iss": "https://other.example.com"}},
		{name: "audience", claims: map[string]any{"aud": "another-client"}},
		{name: "expired token", claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}},
		{name: "empty subject", claims: map[string]any{"sub": ""}},
		{name: "authorized party", claims: map[string]any{"azp": "another-client"}},
		{name: "multiple audiences", claims: map[string]any{"aud": []string{"campfire", "other"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cookie, state := p.flow(t, provider, 0, "subject", tc.claims)
			if tc.badPKCE {
				p.mu.Lock()
				p.challenge = "wrong"
				p.mu.Unlock()
			}

			if tc.expired {
				provider.mu.Lock()
				attempt := provider.attempts[tokenHash(cookie)]
				attempt.expires = time.Now().Add(-time.Second)
				provider.attempts[tokenHash(cookie)] = attempt
				provider.mu.Unlock()
			}

			if tc.badState {
				state = "wrong"
			}

			if tc.badCookie {
				cookie = "wrong"
			}

			if _, err := provider.Complete(context.Background(), cookie, state, "valid"); !errors.Is(err, ErrAuthentication) {
				t.Fatal("invalid flow authenticated", err)
			}
		})
	}
}

func TestOIDCConfigurationValidation(t *testing.T) {
	auth, _, _, _ := oidcFixture(t)
	if provider, err := auth.configureLoginProviders(context.Background(), OIDCConfig{DisableLocal: true}); err != nil || provider != nil {
		t.Fatal("OIDC should be optional", err)
	}

	if enabled, err := auth.LocalLoginEnabled(context.Background()); err != nil || !enabled {
		t.Fatal("local login must remain available without OIDC", err)
	}

	for _, config := range []OIDCConfig{
		{ClientID: "orphan"},
		{AutoLinkEmail: true},
		{Issuer: "http://identity.example.com", ClientID: "campfire", PublicURL: "https://panel.example.com"},
		{Issuer: "https://identity.example.com", ClientID: "campfire"},
		{Issuer: "https://identity.example.com", PublicURL: "https://panel.example.com"},
		{Issuer: "https://identity.example.com", ClientID: "campfire", PublicURL: "http://panel.example.com"},
	} {
		if _, err := auth.configureLoginProviders(context.Background(), config); err == nil {
			t.Fatal("invalid OIDC configuration accepted")
		}
	}
}
