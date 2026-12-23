package repository_test

import (
	"errors"
	"slices"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
)

func TestPruneLoginProvidersIncludesDevicesWithoutSessions(t *testing.T) {
	db, store, _ := authStore(t)

	user := database.User{Username: "owner", RoleID: database.AdminRole}
	if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	const other = "plugin:example.login"

	for _, provider := range []string{"", database.OIDCProvider, other, "plugin:example.retired"} {
		sub := database.PushSubscription{UserID: user.ID, Provider: provider, EndpointDigest: "device-" + provider}
		if err := db.ORM().Omit("User").Create(&sub).Error; err != nil {
			t.Fatal(err)
		}
	}

	check := func(active, want []string) {
		t.Helper()

		if err := store.PruneLoginProviders(t.Context(), active, false); err != nil {
			t.Fatal(err)
		}

		var got []string
		if err := db.ORM().Model(&database.PushSubscription{}).Pluck("provider", &got).Error; err != nil {
			t.Fatal(err)
		}

		slices.Sort(got)

		if !slices.Equal(got, want) {
			t.Fatalf("active %q: devices for %q, want %q", active, got, want)
		}
	}
	check([]string{other, database.OIDCProvider}, []string{"", database.OIDCProvider, other})
	check([]string{other}, []string{"", other})
	check(nil, []string{""})
}

func TestOIDCAdminActivationRevokesLocalLogins(t *testing.T) {
	for _, tc := range []struct {
		name        string
		role        int64
		disabled    bool
		provider    string
		requireOIDC bool
		wantLocal   bool
	}{
		{"promote", database.UserRole, false, database.OIDCProvider, true, false},
		{"re-enable", database.AdminRole, true, database.OIDCProvider, true, false},
		{"optional OIDC", database.UserRole, false, database.OIDCProvider, false, true},
		{"other provider", database.UserRole, false, "plugin:example.login", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, store, _ := authStore(t)
			access := store.Access().WithOIDCPolicy(true, tc.requireOIDC, false)

			owner := database.User{Username: "owner", RoleID: database.AdminRole, PasswordHash: "local"}
			candidate := database.User{Username: "candidate", RoleID: tc.role, Disabled: tc.disabled}

			for _, user := range []*database.User{&owner, &candidate} {
				if err := access.CreateUser(ctx, user); err != nil {
					t.Fatal(err)
				}
			}

			identity := database.UserIdentity{UserID: candidate.ID, Provider: tc.provider, Subject: "candidate"}
			if err := db.ORM().Omit("User").Create(&identity).Error; err != nil {
				t.Fatal(err)
			}

			for _, binding := range []any{
				&database.UserSession{UserID: owner.ID, Hash: "local"},
				&database.PushSubscription{UserID: owner.ID, SessionHash: "expired", EndpointDigest: "local"},
				&database.PushSubscription{UserID: owner.ID, SessionHash: "device", EndpointDigest: "device", Provider: "plugin:example.login"},
			} {
				if err := db.ORM().Omit("User").Create(binding).Error; err != nil {
					t.Fatal(err)
				}
			}

			if err := access.UpdateUser(ctx, candidate.ID, repository.UserUpdate{RoleID: new(database.AdminRole), Disabled: new(false)}); err != nil {
				t.Fatal(err)
			}

			// Includes both cookie and push bindings, even after cookie expiry.
			hashes, err := store.RevocableSessionHashes(ctx, owner.ID)
			if err != nil || slices.Contains(hashes, "local") != tc.wantLocal || slices.Contains(hashes, "expired") != tc.wantLocal || !slices.Contains(hashes, "device") {
				t.Fatal("incorrect surviving login bindings", hashes, err)
			}
		})
	}
}

func TestOnlyNativeLoginsCanReplaceLastAdministrator(t *testing.T) {
	db, store, _ := authStore(t)
	admin := database.User{Username: "admin", RoleID: database.AdminRole, PasswordHash: "local"}
	other := database.User{Username: "other", RoleID: database.AdminRole}

	for _, user := range []*database.User{&admin, &other} {
		if err := db.ORM().Omit("Role").Create(user).Error; err != nil {
			t.Fatal(err)
		}
	}

	link := database.UserIdentity{UserID: other.ID, Provider: "plugin:example.login", Subject: "admin"}
	if err := db.ORM().Omit("User").Create(&link).Error; err != nil {
		t.Fatal(err)
	}

	access := store.Access().WithOIDCPolicy(true, false, false)
	if err := access.DeleteUser(t.Context(), admin.ID); !errors.Is(err, repository.ErrLastAdmin) {
		t.Fatal("plugin-only administrator replaced the recovery account", err)
	}
}
