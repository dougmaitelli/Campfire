package repository_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/limits"
)

func TestPluginLoginRevocation(t *testing.T) {
	for _, change := range []string{"disable", "edit", "disabled edit", "server removal", "suspension"} {
		t.Run(change, func(t *testing.T) {
			db, _, _ := integrationStore(t)
			ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())

			admin := database.User{Username: "admin", RoleID: database.AdminRole}
			if err := db.ORM().Create(&admin).Error; err != nil {
				t.Fatal(err)
			}

			item := loginInstallation("example.log_in")
			item.ServerIDs = []string{"first"}

			item.Manifest.Permissions = append(item.Manifest.Permissions, "events.game")
			if err := store.Create(ctx, item); err != nil {
				t.Fatal(err)
			}

			item.ApprovedBy = admin.ID

			item = savePlugin(t, store, item, plugins.Enabled)
			if change == "disabled edit" {
				item = savePlugin(t, store, item, plugins.Disabled)
			}

			provider := item.LoginProviderID()

			other := loginInstallation("example.logxin").LoginProviderID()
			for _, row := range []any{
				&database.UserSession{UserID: admin.ID, Hash: "browser", Provider: provider},
				&database.PushSubscription{UserID: admin.ID, SessionHash: "pruned", Provider: provider, EndpointDigest: "device"},
				&database.UserSession{UserID: admin.ID, Hash: "other", Provider: other},
				&database.PushSubscription{UserID: admin.ID, SessionHash: "other-phone", Provider: other, EndpointDigest: "other-device"},
			} {
				if err := db.ORM().Omit("User").Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}

			switch change {
			case "disable":
				savePlugin(t, store, item, plugins.Disabled)
			case "edit", "disabled edit":
				item.Settings["channel"] = "updated"
				savePlugin(t, store, item, item.State)
			case "server removal":
				if err := repository.NewServerRepository(db.ORM()).BeginDeletion(ctx, "first"); err != nil {
					t.Fatal(err)
				}
			case "suspension":
				if err := db.ORM().Model(&database.Plugin{}).Where("id = ?", item.Manifest.ID).Update("failures", 4).Error; err != nil {
					t.Fatal(err)
				}

				publishPluginEvent(t, db, gameFact("first", "failure"))

				if suspended, err := store.Finish(ctx, claimPlugin(t, store), repository.PluginResult{State: plugins.RunFailed, Message: "failure"}); err != nil || !suspended {
					t.Fatal("plugin not suspended", err)
				}
			}

			hashes, err := repository.NewAuthRepository(db.ORM()).RevocableSessionHashes(ctx, admin.ID)
			slices.Sort(hashes)

			if err != nil || !slices.Equal(hashes, []string{"other", "other-phone"}) {
				t.Fatal("incorrect surviving bindings", hashes, err)
			}
		})
	}
}

func loginInstallation(id string) plugins.Installation {
	return plugins.Installation{
		Manifest: plugins.Manifest{Schema: 1, APIVersion: 1, ID: id, Name: "Club", Version: "1.0.0", Permissions: []string{plugins.PermissionAuthProvider}, AuthProvider: &plugins.AuthProvider{Issuer: "https://login.example.org"}},
		Digest:   "digest", ModuleDigest: "module", Generation: "initial", State: plugins.Installed,
		Settings: map[string]string{plugins.AuthClientIDKey: "campfire", "channel": "private"}, Secrets: map[string]string{plugins.AuthClientSecretKey: "ref:client", "other": "ref:private"},
	}
}

func TestLoginPlugins(t *testing.T) {
	f := setupPush(t)
	ctx, store := t.Context(), repository.NewPluginRepository(f.db.ORM())
	auth := repository.NewAuthRepository(f.db.ORM())

	for _, name := range []string{"active", "nonadmin", "unapproved", "disabled", "permission", "unconfigured"} {
		item := loginInstallation("example." + name)
		if name == "permission" {
			item.Manifest.Permissions = nil
		}

		if name == "unconfigured" {
			delete(item.Settings, plugins.AuthClientIDKey)
		}

		f.must(store.Create(ctx, item))

		item.ApprovedBy = 1
		if name == "nonadmin" {
			item.ApprovedBy = 2
		}

		if name == "unapproved" {
			item.ApprovedBy = 0
		}

		if name != "disabled" {
			savePlugin(t, store, item, plugins.Enabled)
		}
	}

	items, err := auth.LoginPlugins(ctx)
	f.must(err)

	if len(items) != 1 || items[0].Manifest.ID != "example.active" {
		t.Fatal("unexpected provider selection", len(items))
	}

	item := items[0]
	if item.Manifest.Name != "Club" || item.Generation != "initial+" || item.ApprovedBy != 1 || item.State != plugins.Enabled || len(item.Settings) != 1 || item.Settings[plugins.AuthClientIDKey] != "campfire" || len(item.Secrets) != 1 || item.Secrets[plugins.AuthClientSecretKey] != "ref:client" {
		t.Fatal("incomplete or overbroad provider projection")
	}
}

func enabledLogin(t *testing.T, f *pushFixture) plugins.Installation {
	t.Helper()

	store := repository.NewPluginRepository(f.db.ORM())
	item := loginInstallation("example.login")
	f.must(store.Create(t.Context(), item))
	item.ApprovedBy = 1

	return savePlugin(t, store, item, plugins.Enabled)
}

func TestIdentitySessionBindsAuthority(t *testing.T) {
	f := setupPush(t)
	ctx, db := t.Context(), f.db.ORM()
	auth := repository.NewAuthRepository(db)
	item := enabledLogin(t, f)
	provider := item.LoginProviderID()
	f.must(db.Omit("User").Create(&database.UserIdentity{Provider: provider, Subject: "member", UserID: 2}).Error)
	input := repository.IdentityInput{Subject: "member", Email: "member@example.org", Username: "member"}
	next := database.UserSession{Hash: "next", Provider: provider, LastSeenAt: f.now.Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()}

	bound := repository.PluginLoginAuthority(item)
	if bound.ProviderID() != provider || repository.NativeOIDCAuthority(repository.OIDCAccountOptions{}).ProviderID() != database.OIDCProvider {
		t.Fatal("authority selected the wrong namespace")
	}

	invalid := item

	invalid.Generation = ""
	if (repository.LoginAuthority{}).ProviderID() != "" || repository.PluginLoginAuthority(invalid).ProviderID() != "" {
		t.Fatal("invalid authority exposed a provider")
	}

	item.Settings[plugins.AuthClientIDKey] = "different"
	for _, invalid := range []repository.LoginAuthority{{}, repository.PluginLoginAuthority(item)} {
		if login, err := auth.CreateIdentitySession(ctx, invalid, input, next, time.Now); !errors.Is(err, repository.ErrAuthentication) || login.Hash != "" {
			t.Fatal("accepted missing or mismatched login authority", err)
		}
	}

	login, err := auth.CreateIdentitySession(ctx, bound, input, next, time.Now)
	if err != nil || login.UserID != 2 || login.Provider != provider {
		t.Fatal("mutating the installation changed the bound authority", err)
	}
}

func TestPluginLoginExplicitLink(t *testing.T) {
	f := setupPush(t)
	ctx, db := t.Context(), f.db.ORM()
	item := enabledLogin(t, f)
	auth := repository.NewAuthRepository(db)

	f.must(f.sub(1, "first", "phone", "a"))
	f.must(db.Model(&database.UserSession{}).Where("hash = ?", "first").Updates(map[string]any{"created_at": f.now.Add(-time.Minute).Unix(), "stay_signed_in": true}).Error)
	f.must(db.Model(&database.User{}).Where("id = ?", 1).Updates(map[string]any{"email": "local@example.org", "oidc_link_email": "local@example.org"}).Error)
	f.must(db.Omit("User").Create(&database.UserMFA{UserID: 1, SecretRef: "ref:device", LastCounter: 7, RecoveryHashes: []string{"unused"}}).Error)
	before, _, err := auth.Session(ctx, "first", f.now)
	f.must(err)

	input := repository.IdentityInput{Subject: "stable", Email: before.User.Email, Username: "plugin", Name: "Changed", Picture: "https://example.org/avatar", EmailVerified: true}

	next := database.UserSession{Hash: "rotated", LastSeenAt: f.now.Unix(), CreatedAt: f.now.Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()}
	if _, err := auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), input, next, time.Now); !errors.Is(err, repository.ErrAuthentication) {
		t.Fatal("auto-link or provisioning was allowed", err)
	}

	// A native admin makes DisableLocal effective; a plugin must still ignore it.
	f.must(db.Omit("User").Create(&database.UserIdentity{Provider: database.OIDCProvider, Subject: "admin", UserID: 1}).Error)

	input.LinkUserID, input.LinkSessionHash = 1, "first"

	next.Hash = "other"
	if _, err := auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), input, next, time.Now); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatal("expected failed rotation", err)
	}

	if linked, err := auth.LinkedProviders(ctx, 1, item.LoginProviderID()); err != nil || linked[item.LoginProviderID()] {
		t.Fatal("identity escaped rollback", err)
	}

	next.Hash = "rotated"
	login, err := auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), input, next, time.Now)
	f.must(err)

	if login.Provider != item.LoginProviderID() || login.UserID != 1 || login.User.Role.ID != database.AdminRole || login.CreatedAt != before.CreatedAt || login.ExpiresAt != before.ExpiresAt || !login.StaySignedIn {
		t.Fatal("incorrect browser rotation")
	}

	var sub database.PushSubscription
	f.must(db.Take(&sub, "endpoint = ?", "phone").Error)

	if sub.Provider != login.Provider || sub.SessionHash != login.Hash {
		t.Fatal("device not rotated with browser")
	}

	if _, _, err := auth.Session(ctx, "first", f.now); !errors.Is(err, repository.ErrAuthentication) {
		t.Fatal("original browser still live", err)
	}

	next.Hash, next.Provider = "login", database.OIDCProvider
	input.LinkUserID, input.LinkSessionHash, input.Email = 0, "", "forged@example.org"
	login, err = auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), input, next, time.Now)
	f.must(err)

	if login.UserID != before.UserID || login.Provider != item.LoginProviderID() || login.User.Name != before.User.Name || login.User.Email != before.User.Email || login.User.Username != before.User.Username || login.User.Picture != "" || login.User.OIDCNameManaged || login.User.OIDCEmailManaged || login.User.OIDCLinkEmail == nil || *login.User.OIDCLinkEmail != before.User.Email {
		t.Fatal("changed local account or provider")
	}

	factor, err := auth.MFA(ctx, 1)
	if err != nil || factor.SecretRef != "ref:device" || factor.LastCounter != 7 || !slices.Equal(factor.RecoveryHashes, []string{"unused"}) {
		t.Fatal("changed local MFA", err)
	}

	if _, _, err := auth.Session(ctx, "second", f.now); err != nil {
		t.Fatal("revoked local recovery session", err)
	}
}

func TestPluginLoginUninstall(t *testing.T) {
	f := setupPush(t)
	ctx, store := t.Context(), repository.NewPluginRepository(f.db.ORM())
	item := enabledLogin(t, f)
	auth := repository.NewAuthRepository(f.db.ORM())
	input := repository.IdentityInput{Subject: "stable", LinkUserID: 1, LinkSessionHash: "first"}
	next := database.UserSession{Hash: "one", LastSeenAt: f.now.Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()}
	_, err := auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), input, next, time.Now)
	f.must(err)

	old := item.LoginProviderID()
	item = savePlugin(t, store, item, plugins.Disabled)
	item = savePlugin(t, store, item, plugins.Enabled)
	next.Hash = "two"
	login := repository.IdentityInput{Subject: input.Subject}
	_, err = auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), login, next, time.Now)
	f.must(err)

	item.Settings[plugins.AuthClientIDKey] = "another"
	item = savePlugin(t, store, item, plugins.Enabled)

	next.Hash = "three"
	if _, err := auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), login, next, time.Now); !errors.Is(err, repository.ErrAuthentication) {
		t.Fatal("new client inherited an old link", err)
	}

	input.LinkSessionHash = "second"
	_, err = auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), input, next, time.Now)
	f.must(err)
	f.must(f.db.ORM().Omit("User").Create(&database.UserIdentity{UserID: 1, Provider: database.OIDCProvider, Subject: input.Subject}).Error)

	item = savePlugin(t, store, item, plugins.Disabled)
	f.must(store.Remove(ctx, item.Manifest.ID, item.Generation))

	linked, err := auth.LinkedProviders(ctx, 1, old, item.LoginProviderID(), database.OIDCProvider)
	if err != nil || len(linked) != 1 || !linked[database.OIDCProvider] {
		t.Fatal("incorrect links after uninstall", linked, err)
	}
}

func TestPluginLoginApprovalRevocation(t *testing.T) {
	for _, change := range []string{"disable", "demote", "delete"} {
		t.Run(change, func(t *testing.T) {
			f := setupPush(t)
			ctx, db := t.Context(), f.db.ORM()
			item := enabledLogin(t, f)
			auth := repository.NewAuthRepository(db)
			store := repository.NewPluginRepository(db)
			unrelated := installPlugin(t, store, "example.other")
			unrelated.ApprovedBy = 1
			unrelated = savePlugin(t, store, unrelated, plugins.Enabled)

			f.must(db.Create(&database.User{ID: 3, Username: "backup", RoleID: database.AdminRole, PasswordHash: "encoded"}).Error)
			f.must(f.sub(2, "other", "phone", "b"))

			input := repository.IdentityInput{Subject: "member", LinkUserID: 2, LinkSessionHash: "other"}
			next := database.UserSession{Hash: "member", LastSeenAt: f.now.Unix()}
			_, err := auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), input, next, time.Now)
			f.must(err)

			second := loginInstallation("example.second")
			f.must(store.Create(ctx, second))
			second.ApprovedBy = 1
			second = savePlugin(t, store, second, plugins.Enabled)
			f.must(db.Omit("User").Create(&database.UserSession{Hash: "second-provider", UserID: 2, Provider: second.LoginProviderID()}).Error)
			f.must(db.Omit("User").Create(&database.PushSubscription{UserID: 2, SessionHash: "second-provider", Provider: second.LoginProviderID(), EndpointDigest: "second-provider"}).Error)

			switch change {
			case "delete":
				f.must(auth.Access().DeleteUser(ctx, 1))
			case "disable":
				f.must(auth.Access().UpdateUser(ctx, 1, repository.UserUpdate{Disabled: new(true)}))
			case "demote":
				f.must(auth.Access().UpdateUser(ctx, 1, repository.UserUpdate{RoleID: new(database.UserRole)}))
			}

			var remaining int64
			f.must(db.Model(&database.PushSubscription{}).Where("provider = ?", second.LoginProviderID()).Count(&remaining).Error)

			if remaining != 0 {
				t.Fatal("second registration retained push credentials")
			}

			if got, err := store.Get(ctx, second.Manifest.ID); err != nil || got.Generation == second.Generation {
				t.Fatal("second registration was not rotated", err)
			}

			if got, err := store.Get(ctx, unrelated.Manifest.ID); err != nil || got.Generation != unrelated.Generation || got.Settings["channel"] != "public" || got.Secrets["password"] != "ref:first" {
				t.Fatal("unrelated plugin changed", err)
			}

			if active, err := auth.LoginPlugins(ctx); err != nil || len(active) != 0 {
				t.Fatal("stale approval listed", err)
			}

			if hashes, err := auth.RevocableSessionHashes(ctx, 2); err != nil || len(hashes) != 0 {
				t.Fatal("stale approval retained member credentials", hashes, err)
			}

			if change != "delete" {
				f.must(auth.Access().UpdateUser(ctx, 1, repository.UserUpdate{RoleID: new(database.AdminRole), Disabled: new(false)}))

				next.Hash = "pending"
				if _, err := auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(item), repository.IdentityInput{Subject: input.Subject}, next, time.Now); !errors.Is(err, repository.ErrAuthentication) {
					t.Fatal("restoring approver revived pending flow", err)
				}
			}
		})
	}
}

func TestPluginLoginRejectsStaleLinksAndConflicts(t *testing.T) {
	f := setupPush(t)
	ctx, db := t.Context(), f.db.ORM()
	item := enabledLogin(t, f)
	auth := repository.NewAuthRepository(db)
	now := func() time.Time { return f.now }
	next := database.UserSession{Hash: "next", LastSeenAt: f.now.Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()}
	f.must(db.Omit("User").Create(&database.UserIdentity{Provider: item.LoginProviderID(), Subject: "stable", UserID: 2}).Error)

	reject := func(candidate plugins.Installation, input repository.IdentityInput, want error) {
		t.Helper()

		if got, err := auth.CreateIdentitySession(ctx, repository.PluginLoginAuthority(candidate), input, next, now); !errors.Is(err, want) || got.Hash != "" {
			t.Fatalf("subject %q, link %q: got %v, want %v", input.Subject, input.LinkSessionHash, err, want)
		}
	}
	login := repository.IdentityInput{Subject: "stable"}
	stale := item
	stale.ApprovedBy = 2
	reject(stale, login, repository.ErrAuthentication)
	stale = item
	stale.Settings = map[string]string{plugins.AuthClientIDKey: "wrong"}
	reject(stale, repository.IdentityInput{Subject: "stable", LinkUserID: 1, LinkSessionHash: "first"}, repository.ErrAuthentication)
	reject(item, repository.IdentityInput{Subject: "other"}, repository.ErrAuthentication)
	reject(item, repository.IdentityInput{Subject: "stable", LinkSessionHash: "first"}, repository.ErrAuthentication)
	reject(item, repository.IdentityInput{Subject: "stable", CredentialVersion: 1}, repository.ErrAuthentication)

	next.Hash = "other"

	reject(item, repository.IdentityInput{Subject: "stable", LinkUserID: 2, LinkSessionHash: "other"}, repository.ErrAuthentication)

	next.Hash = "next"

	reject(item, repository.IdentityInput{Subject: "stable", LinkUserID: 1, LinkSessionHash: "first"}, repository.ErrAccessConflict)
	reject(item, repository.IdentityInput{Subject: "replace", LinkUserID: 2, LinkSessionHash: "other"}, repository.ErrAccessConflict)
	reject(item, repository.IdentityInput{Subject: "new", LinkUserID: 1, LinkSessionHash: "other"}, repository.ErrAuthentication)
	reject(item, repository.IdentityInput{Subject: "new", LinkUserID: 1, LinkSessionHash: "first", CredentialVersion: 1}, repository.ErrAuthentication)
	reject(item, repository.IdentityInput{Subject: " 	 ", LinkUserID: 1, LinkSessionHash: "first"}, repository.ErrAuthentication)
	reject(item, repository.IdentityInput{Subject: "bad\x00subject", LinkUserID: 1, LinkSessionHash: "first"}, repository.ErrAuthentication)
	link := repository.IdentityInput{Subject: "new", LinkUserID: 1, LinkSessionHash: "first"}
	session := db.Model(&database.UserSession{}).Where("hash = ?", "first")
	f.must(session.Updates(map[string]any{"created_at": f.now.Add(-limits.RecentAuthenticationWindow).Unix(), "stay_signed_in": true}).Error)
	reject(item, link, repository.ErrRecentAuthenticationRequired)
	f.must(db.Model(&database.UserSession{}).Where("hash = ?", "first").Update("expires_at", f.now.Unix()).Error)
	reject(item, link, repository.ErrAuthentication)
	f.must(auth.Access().UpdateUser(ctx, 2, repository.UserUpdate{Disabled: new(true)}))
	reject(item, login, repository.ErrAuthentication)

	if linked, err := auth.LinkedProviders(ctx, 1, item.LoginProviderID()); err != nil || linked[item.LoginProviderID()] {
		t.Fatal("rejected link changed identities", err)
	}
}
