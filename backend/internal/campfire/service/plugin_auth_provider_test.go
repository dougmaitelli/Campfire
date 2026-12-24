package service

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/panelorigin"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/secretstore"
)

func pluginAuthProviderFixture(t *testing.T) (*PluginService, plugins.Manifest, Principal, Principal) {
	t.Helper()

	activity, db, _, owner := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), activity.lifecycle)

	admin, err := activity.principal(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}

	m := plugins.Manifest{Schema: 1, APIVersion: 1, ID: "example.login", Name: "Login", Version: "1.0.0",
		Permissions: []string{plugins.PermissionAuthProvider}, AuthProvider: &plugins.AuthProvider{Issuer: "https://login.example.org"}}

	return s, m, admin, owner
}

func TestPluginAuthProviderRedirectMatchesCallback(t *testing.T) {
	const issuer = "https://login.example.org"

	const want = "https://panel.example.test/api/v1/auth/plugins/example.login/callback"

	origin, err := panelorigin.Parse("127.0.0.1:8080", "https://Panel.example.test:443/")
	if err != nil {
		t.Fatal(err)
	}

	item := plugins.Installation{
		Manifest: plugins.Manifest{ID: "example.login", AuthProvider: &plugins.AuthProvider{Issuer: issuer}},
		Settings: map[string]string{plugins.AuthClientIDKey: "campfire"},
	}
	provider := testOIDCAt(t, issuer, want)
	local, _ := url.Parse(provider.server.URL)
	source := pluginLogins{publicURL: origin.URL, transport: loginTransport(func(req *http.Request) (*http.Response, error) {
		r := req.Clone(req.Context())
		r.URL.Scheme, r.URL.Host = local.Scheme, local.Host

		return http.DefaultTransport.RoundTrip(r)
	})}

	begin, err := source.discover(t.Context(), &item)
	if err != nil {
		t.Fatal(err)
	}

	target, _ := begin("state", false)

	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}

	callback := PluginLoginCallbackURL(origin.URL, item.Manifest.ID)
	if redirect := u.Query().Get("redirect_uri"); redirect != want || redirect != callback {
		t.Fatalf("redirect_uri %q and advertised callback %q must both match %q", redirect, callback, want)
	}
}

func TestPluginAuthProviderEnable(t *testing.T) {
	s, m, admin, owner := pluginAuthProviderFixture(t)
	ctx := t.Context()
	adminCtx := WithActor(ctx, admin)

	pkg, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	approval := plugins.Approval{Digest: pkg.Digest, Permissions: m.Permissions}
	if _, err := s.Enable(adminCtx, m.ID, pkg.Revision, approval); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("enabled provider without a client ID", err)
	}

	config := plugins.Config{Digest: pkg.Digest, Settings: map[string]string{"_auth_client_id": "   "}}
	if _, err := s.Configure(ctx, m.ID, pkg.Revision, config); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("accepted blank client ID", err)
	}

	config.Settings["_auth_client_id"] = "campfire"

	configured, err := s.Configure(ctx, m.ID, pkg.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Enable(WithActor(ctx, owner), m.ID, configured.Revision, approval); !errors.Is(err, repository.ErrAccessDenied) {
		t.Fatal("non-admin approved provider", err)
	}

	token := admin
	token.APITokenID = 1

	if _, err := s.Enable(WithActor(ctx, token), m.ID, configured.Revision, approval); !errors.Is(err, repository.ErrAccessDenied) {
		t.Fatal("admin token approved provider outside a browser session", err)
	}

	if _, err := s.Enable(ctx, m.ID, configured.Revision, approval); !errors.Is(err, repository.ErrAccessDenied) {
		t.Fatal("approved without a session", err)
	}

	enabled, err := s.Enable(adminCtx, m.ID, configured.Revision, approval)
	if err != nil {
		t.Fatal("public client requires no secret", err)
	}

	item, err := s.store.Get(ctx, m.ID)
	if err != nil || item.State != plugins.Enabled || item.ApprovedBy != admin.UserID {
		t.Fatal("missing provider approval", err)
	}

	config.Settings = map[string]string{}
	if _, err := s.Configure(ctx, m.ID, enabled.Revision, config); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("removed the ID of an enabled client", err)
	}
}

func TestPluginAuthProviderCredentials(t *testing.T) {
	s, m, admin, _ := pluginAuthProviderFixture(t)
	ctx := WithActor(t.Context(), admin)
	m.Actions = []plugins.Action{{ID: "accept", Name: "Accept", Triggers: []plugins.ActionMode{plugins.ActionWebhook}}}
	m.Settings = []plugins.Setting{{Key: "channel", Type: "string"}}

	pkg, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	secret := rand.Text()
	config := plugins.Config{Digest: pkg.Digest, Settings: map[string]string{
		"_auth_client_id": "campfire", "_auth_client_secret": secret, plugins.WebhookSecretKey: strings.Repeat("x", 32), "channel": "public",
	}}

	configured, err := s.Configure(ctx, m.ID, pkg.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	item, err := s.store.Get(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}

	ref := item.Secrets[plugins.AuthClientSecretKey]
	if value, err := s.secrets.Get(ref); err != nil || value != secret {
		t.Fatal("client secret was not stored in the credential store", err)
	}

	public, err := json.Marshal(configured)
	if err != nil || bytes.Contains(public, []byte(secret)) || bytes.Contains(public, []byte(ref)) || configured.Settings[plugins.AuthClientIDKey] != "campfire" ||
		!slices.Equal(configured.ConfiguredSecrets, []string{plugins.AuthClientSecretKey, plugins.WebhookSecretKey}) {
		t.Fatal("expected public client ID and configured indicators only", err)
	}

	values, err := s.values(item)
	if err != nil || len(values) != 1 || values["channel"] != "public" {
		t.Fatal("guest settings did not exclude all host credentials", err)
	}

	approval := plugins.Approval{Digest: pkg.Digest, Permissions: m.Permissions}

	enabled, err := s.Enable(ctx, m.ID, configured.Revision, approval)
	if err != nil {
		t.Fatal(err)
	}

	config.Settings = map[string]string{plugins.AuthClientIDKey: "campfire"}

	saved, err := s.Configure(ctx, m.ID, enabled.Revision, config)
	if err != nil || !slices.Equal(saved.ConfiguredSecrets, configured.ConfiguredSecrets) {
		t.Fatal("omitting credentials cleared them", err)
	}

	config.Settings[plugins.AuthClientSecretKey] = ""

	cleared, err := s.Configure(ctx, m.ID, saved.Revision, config)
	if err != nil || !slices.Equal(cleared.ConfiguredSecrets, []string{plugins.WebhookSecretKey}) {
		t.Fatal("could not clear only the optional secret", err)
	}

	if _, err := s.secrets.Get(ref); !errors.Is(err, secretstore.ErrUnavailable) {
		t.Fatal("cleared client secret retained", err)
	}
}

func TestPluginAuthProviderMissingSecret(t *testing.T) {
	s, m, admin, _ := pluginAuthProviderFixture(t)
	ctx := WithActor(t.Context(), admin)

	pkg, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	config := plugins.Config{Digest: pkg.Digest, Settings: map[string]string{plugins.AuthClientIDKey: "campfire", plugins.AuthClientSecretKey: rand.Text()}}
	if _, err := s.Configure(ctx, m.ID, pkg.Revision, config); err != nil {
		t.Fatal(err)
	}

	item, err := s.store.Get(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.secrets.Delete(item.Secrets[plugins.AuthClientSecretKey]); err != nil {
		t.Fatal(err)
	}

	approval := plugins.Approval{Digest: pkg.Digest, Permissions: m.Permissions}
	if _, err := s.Enable(ctx, m.ID, item.Generation, approval); !errors.Is(err, plugins.ErrUnavailable) {
		t.Fatal("enabled a confidential client with an unreadable secret", err)
	}
}

func TestPluginAuthProviderIssuerChange(t *testing.T) {
	s, m, _, _ := pluginAuthProviderFixture(t)
	ctx := t.Context()

	m.Permissions = append(m.Permissions, "events.game")
	m.AuthProvider.Issuer = "https://login.example.org/first"
	m.Settings = []plugins.Setting{{Key: "channel", Type: "string"}}

	pkg, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	configure := func(view plugins.View) plugins.Installation {
		t.Helper()

		config := plugins.Config{Digest: view.Digest, Settings: map[string]string{
			plugins.AuthClientIDKey: "campfire", plugins.AuthClientSecretKey: rand.Text(), "channel": "public",
		}}
		if _, err := s.Configure(ctx, m.ID, view.Revision, config); err != nil {
			t.Fatal(err)
		}

		item, err := s.store.Get(ctx, m.ID)
		if err != nil || item.Secrets[plugins.AuthClientSecretKey] == "" {
			t.Fatal("missing client secret", err)
		}

		return item
	}

	checkRetired := func(view plugins.View, previous plugins.Installation) {
		t.Helper()

		if view.Settings["channel"] != "public" || len(view.Settings) != 1 || len(view.ConfiguredSecrets) != 0 {
			t.Error("issuer change should retain only the ordinary setting")
		}

		if _, err := s.secrets.Get(previous.Secrets[plugins.AuthClientSecretKey]); !errors.Is(err, secretstore.ErrUnavailable) {
			t.Error("issuer change did not retire encrypted client credential", err)
		}
	}

	first := configure(pkg)
	m.Version = "1.1.0"

	same, err := s.Update(ctx, m.ID, first.Generation, pluginBundle(t, m, 0))
	if err != nil || same.Settings[plugins.AuthClientIDKey] != "campfire" || !slices.Contains(same.ConfiguredSecrets, plugins.AuthClientSecretKey) {
		t.Fatal("same issuer lost client credentials", err)
	}

	m.Version, m.AuthProvider.Issuer = "1.2.0", "https://login.example.org/second"

	changed, err := s.Update(ctx, m.ID, same.Revision, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	checkRetired(changed, first)
	second := configure(changed)

	rolled, err := s.Rollback(ctx, m.ID, second.Generation)
	if err != nil {
		t.Fatal(err)
	}

	checkRetired(rolled, second)
}
