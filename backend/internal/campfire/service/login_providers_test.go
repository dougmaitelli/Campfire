package service

import (
	"errors"
	"slices"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/webpush"
)

func TestLoginProvidersFilterSessionsAndPreserveIndependentLogins(t *testing.T) {
	ctx := t.Context()
	auth, db, issuer, config := oidcFixture(t)
	config.DisableLocal = true

	const first, second = "plugin:example.first", "plugin:example.second"

	provider, err := auth.ConfigureLoginProviders(ctx, config, first, second)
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

		if err := auth.store.CreateSession(ctx, session, "", time.Now()); err != nil {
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

		listed, err := auth.Sessions(ctx, tokens[current])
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

	auth = NewAuthService(auth.store)
	if _, err := auth.ConfigureLoginProviders(ctx, config, second); err != nil {
		t.Fatal(err)
	}

	checkSessions(second, database.OIDCProvider, second)
	checkDevices(second)

	auth = NewAuthService(auth.store)
	if _, err := auth.ConfigureLoginProviders(ctx, OIDCConfig{}, first, second); err != nil {
		t.Fatal(err)
	}

	checkSessions(second, second)

	for _, id := range []string{"", first, database.OIDCProvider} {
		if _, _, err := auth.Session(ctx, tokens[id]); !errors.Is(err, ErrAuthentication) {
			t.Fatalf("revoked %q session revived: %v", id, err)
		}
	}
}

func TestLoginProvidersRejectReservedAndDuplicateIDs(t *testing.T) {
	auth, _, _, _ := oidcFixture(t)

	for _, ids := range [][]string{{""}, {database.OIDCProvider}, {"plugin:example.one", "plugin:example.one"}} {
		if _, err := auth.ConfigureLoginProviders(t.Context(), OIDCConfig{}, ids...); err == nil {
			t.Fatalf("registered invalid providers %q", ids)
		}
	}
}
