package service

import (
	"errors"
	"slices"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/webpush"

	"gorm.io/gorm"
)

func approveLoginPlugin(t *testing.T, db *database.Database, id string) string {
	t.Helper()

	m := plugins.Manifest{Schema: 1, APIVersion: 1, ID: id, Name: "Club", Version: "1.0.0", Permissions: []string{plugins.PermissionAuthProvider}, AuthProvider: &plugins.AuthProvider{Issuer: "https://login.example.org"}}

	row := database.Plugin{ID: id, Manifest: m, State: plugins.Enabled, ApprovedBy: 1, Generation: "active", Settings: map[string]string{plugins.AuthClientIDKey: "campfire"}, SecretRefs: map[string]string{}}
	if err := db.ORM().Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	return (plugins.Installation{Manifest: m, Settings: row.Settings}).LoginProviderID()
}

func TestLoginProvidersFilterSessionsAndPreserveIndependentLogins(t *testing.T) {
	ctx := t.Context()
	auth, db, issuer, config := oidcFixture(t)
	config.DisableLocal = true

	first := approveLoginPlugin(t, db, "example.first")
	second := approveLoginPlugin(t, db, "example.second")

	auth.WithLoginSource(PluginLogins(config.PublicURL, nil))

	provider, err := auth.configureLoginProviders(ctx, config)
	if err != nil {
		t.Fatal(err)
	}

	link := database.UserIdentity{UserID: 1, Provider: first, Subject: "admin"}
	if err := db.ORM().Omit("User").Create(&link).Error; err != nil {
		t.Fatal(err)
	}

	if enabled, err := auth.LocalLoginEnabled(ctx); err != nil || !enabled {
		t.Fatal("a plugin link disabled password recovery", err)
	}

	push := repository.NewPushRepository(db.ORM())
	tokens := make(map[string]string)

	for _, id := range []string{"", first, second, "unknown"} {
		session, raw := newUserSession(1, 1, time.Now(), false)
		session.Provider = id
		tokens[id] = raw

		if err := db.ORM().Omit("User").Create(&session).Error; err != nil {
			t.Fatal(err)
		}

		if id == "unknown" {
			continue
		}

		if err := push.Upsert(ctx, 1, session.Hash, webpush.Subscription{Endpoint: "https://web.push.apple.com/" + raw}); err != nil {
			t.Fatal(err)
		}
	}

	if _, _, err := auth.Session(ctx, tokens["unknown"]); !errors.Is(err, ErrAuthentication) {
		t.Fatal("unexpected provider accepted", err)
	}

	checkSessions := func(current string, want ...string) {
		t.Helper()

		owner, _, err := auth.Session(ctx, tokens[current])
		if err != nil {
			t.Fatal(err)
		}

		listed, err := auth.Sessions(ctx, owner)
		if err != nil || len(listed) != len(want) {
			t.Fatalf("sessions for %q: got %v, want providers %v: %v", current, listed, want, err)
		}

		for _, id := range want {
			session, _, err := auth.Session(ctx, tokens[id])
			if err != nil || session.Provider != id {
				t.Fatalf("provider %q unavailable: %v", id, err)
			}

			sessionID := tokenHash(session.Hash)

			if !slices.ContainsFunc(listed, func(item LoginSession) bool {
				return item.ID == sessionID && item.Current == (id == current)
			}) {
				t.Fatalf("missing or misidentified session for %q", id)
			}
		}
	}
	checkDevices := func(want ...string) {
		t.Helper()

		var devices []string
		if err := db.ORM().Model(&database.PushSubscription{}).Order("provider").Pluck("provider", &devices).Error; err != nil || !slices.Equal(devices, want) {
			t.Fatalf("push providers: got %q, want %q: %v", devices, want, err)
		}
	}

	checkSessions(first, "", first, second)
	checkDevices("", first, second)

	// The first native admin link disables passwords, not other providers.
	cookie, state := issuer.flow(t, provider, 1, "admin", nil)

	login, err := provider.Complete(ctx, cookie, state, "valid")
	if err != nil {
		t.Fatal(err)
	}

	tokens[database.OIDCProvider] = login.Token
	checkSessions(database.OIDCProvider, database.OIDCProvider, first, second)
	checkDevices(first, second)

	// A policy filter can hide a surviving login. Check storage before the
	// next startup gets a chance to prune it.
	var local int64
	if err := db.ORM().Model(&database.UserSession{}).Where("hash = ?", tokenHash(tokens[""])).Count(&local).Error; err != nil || local != 0 {
		t.Fatal("linking the first OIDC administrator retained a local session", err)
	}

	setFirst := func(state plugins.InstallationState) {
		t.Helper()

		if err := db.ORM().Model(&database.Plugin{}).Where("id = ?", "example.first").Update("state", state).Error; err != nil {
			t.Fatal(err)
		}
	}
	setFirst(plugins.Disabled)

	auth = NewAuthService(auth.store).WithLoginSource(PluginLogins(config.PublicURL, nil))
	if err := auth.ConfigureLoginProviders(ctx, config); err != nil {
		t.Fatal(err)
	}

	checkSessions(second, database.OIDCProvider, second)
	checkDevices(second)

	setFirst(plugins.Enabled)

	auth = NewAuthService(auth.store).WithLoginSource(PluginLogins(config.PublicURL, nil))
	if err := auth.ConfigureLoginProviders(ctx, OIDCConfig{}); err != nil {
		t.Fatal(err)
	}

	checkSessions(second, second)

	for _, id := range []string{"", first, database.OIDCProvider} {
		if _, _, err := auth.Session(ctx, tokens[id]); !errors.Is(err, ErrAuthentication) {
			t.Fatalf("revoked %q session revived: %v", id, err)
		}
	}
}

func TestLoginProvidersRejectDuplicateRegistrations(t *testing.T) {
	auth, db, _, config := oidcFixture(t)
	approveLoginPlugin(t, db, "example.first")

	source := PluginLogins(config.PublicURL, nil)
	auth.WithLoginSource(source).WithLoginSource(source)

	if err := auth.ConfigureLoginProviders(t.Context(), OIDCConfig{}); err == nil {
		t.Fatal("registered duplicate providers")
	}
}

func TestLoginProviderSessionReads(t *testing.T) {
	ctx := t.Context()
	auth, db, _, config := oidcFixture(t)
	first := approveLoginPlugin(t, db, "example.first")
	approveLoginPlugin(t, db, "example.second")
	auth.WithLoginSource(PluginLogins(config.PublicURL, nil))

	if err := auth.ConfigureLoginProviders(ctx, config); err != nil {
		t.Fatal(err)
	}

	session, raw := newUserSession(1, 1, time.Now(), false)

	session.Provider = first
	if err := db.ORM().Omit("User").Create(&session).Error; err != nil {
		t.Fatal(err)
	}

	var pluginRows, identityReads int64

	if err := db.ORM().Callback().Query().After("gorm:query").Register("test:provider-reads", func(tx *gorm.DB) {
		switch tx.Statement.Table {
		case "plugins":
			pluginRows += tx.RowsAffected
		case "user_identities":
			identityReads++
		}
	}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := auth.Session(ctx, raw); err != nil || pluginRows != 1 {
		t.Errorf("session read %d provider rows, want one: %v", pluginRows, err)
	}

	choices, err := auth.LoginChoices(ctx, 1, true)
	if err != nil || len(choices) != 3 || identityReads != 1 {
		t.Errorf("%d choices, %d identity queries, want 3 and 1: %v", len(choices), identityReads, err)
	}

	if err := db.ORM().Model(&database.Plugin{}).Where("id = ?", "example.first").Update("settings", `{"_auth_client_id":"changed"}`).Error; err != nil {
		t.Fatal(err)
	}

	if _, _, err := auth.Session(ctx, raw); !errors.Is(err, ErrAuthentication) {
		t.Fatal("accepted an old provider binding", err)
	}
}
func TestLoginProviderCannotBeSelectedByPasswordSession(t *testing.T) {
	auth, db, _, _ := oidcFixture(t)
	provider := approveLoginPlugin(t, db, "example.first")

	for _, id := range []string{provider, database.OIDCProvider} {
		session, _ := newUserSession(1, 1, time.Now(), false)
		session.Provider = id

		if err := auth.store.CreateSession(t.Context(), session, "", time.Now()); !errors.Is(err, ErrAuthentication) {
			t.Error("accepted a password session with an external authority", err)
		}
	}
}
