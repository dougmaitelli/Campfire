package repository_test

import (
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/utils"
)

func oidcLogin(t *testing.T, store *repository.AuthRepository, input repository.IdentityInput) (database.User, error) {
	t.Helper()
	return oidcLoginWithPolicy(t, store, input, repository.OIDCAccountOptions{})
}

func oidcLoginWithPolicy(t *testing.T, store *repository.AuthRepository, input repository.IdentityInput, policy repository.OIDCAccountOptions) (database.User, error) {
	t.Helper()

	now := time.Now()
	session := database.UserSession{Hash: rand.Text(), CreatedAt: now.Unix(), LastSeenAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	login, err := store.CreateIdentitySession(t.Context(), repository.NativeOIDCAuthority(policy), input, session, time.Now)

	return login.User, err
}

func TestUserIdentityProviderIsolation(t *testing.T) {
	db, store, _ := authStore(t)
	ctx := t.Context()

	admin := database.User{Username: "admin", RoleID: database.AdminRole}
	if err := db.ORM().Omit("Role").Create(&admin).Error; err != nil {
		t.Fatal(err)
	}

	other := database.UserIdentity{Provider: "plugin:example.login", Subject: "shared", UserID: admin.ID}
	if err := db.ORM().Omit("User").Create(&other).Error; err != nil {
		t.Fatal(err)
	}

	if ready, err := store.HasProviderAdmin(ctx, database.OIDCProvider); err != nil || ready {
		t.Fatal("another provider made OIDC-only sign-in available", err)
	}

	player, err := oidcLogin(t, store, repository.IdentityInput{Subject: other.Subject, Username: "player", Email: "player@example.test"})
	if err != nil || player.ID == admin.ID || player.RoleID != database.UserRole {
		t.Fatal("same subject at another provider selected the administrator", player.ID, err)
	}

	var linked database.UserIdentity
	if err := db.ORM().Take(&linked, "user_id = ?", player.ID).Error; err != nil || linked.CreatedAt <= 0 {
		t.Fatal("new link missing its creation time", err)
	}

	if err := db.ORM().Omit("User").Create(&database.UserIdentity{Provider: other.Provider, Subject: "player", UserID: player.ID}).Error; err != nil {
		t.Fatal("one account could not link two providers", err)
	}

	if err := db.ORM().Omit("User").Create(&database.UserIdentity{Provider: database.OIDCProvider, Subject: other.Subject, UserID: admin.ID}).Error; err == nil {
		t.Fatal("same provider subject linked to two accounts")
	}
}

func TestOIDCProvisioningAfterFirstSignIn(t *testing.T) {
	db, store, _ := authStore(t)
	ctx := t.Context()

	admin := database.User{Username: "admin", RoleID: database.AdminRole}
	if err := db.ORM().Omit("Role").Create(&admin).Error; err != nil {
		t.Fatal(err)
	}

	access := store.Access().WithOIDCPolicy(true, false, true)
	input := repository.IdentityInput{Subject: "player-subject", Username: "returning-player", Email: "Élodie@bücher.test", EmailVerified: true}
	policy := repository.OIDCAccountOptions{AutoLinkEmail: true}

	player, err := oidcLoginWithPolicy(t, store, input, policy)
	if err != nil {
		t.Fatal(err)
	}
	// Profiles from before schema 12 can retain the provider's domain spelling.
	if err := db.ORM().Model(&player).Update("email", "Élodie@BÜCHER.test").Error; err != nil {
		t.Fatal(err)
	}

	address := utils.NormalizeEmail(input.Email)

	pending := database.User{Username: "future-player", RoleID: database.CreatorRole, Email: address, OIDCLinkEmail: &address}
	if err := access.CreateUser(ctx, &pending); !errors.Is(err, repository.ErrAccessConflict) || !strings.Contains(err.Error(), player.Username) {
		t.Fatal("expected a conflict identifying the existing account", err)
	}

	other := utils.NormalizeEmail("élodie@bücher.test")

	pending.Email, pending.OIDCLinkEmail = other, &other
	if err := access.CreateUser(ctx, &pending); err != nil {
		t.Fatal("distinct mailbox should be available", err)
	}

	if err := access.UpdateUser(ctx, pending.ID, repository.UserUpdate{Email: &address}); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatal("could reassign the existing player's email to a pending account", err)
	}

	saved, err := access.User(ctx, pending.ID)
	if err != nil || saved.Email != other || saved.OIDCLinkEmail == nil || *saved.OIDCLinkEmail != other {
		t.Fatal("failed assignment changed the reservation", err)
	}

	returning, err := oidcLoginWithPolicy(t, store, input, policy)
	if err != nil || returning.ID != player.ID || returning.RoleID != database.UserRole {
		t.Fatal("provisioning changed the returning player's access", err)
	}
}

func TestOIDCUsernameAvailability(t *testing.T) {
	for _, scenario := range []string{"available", "collision", "case insensitive", "deleted account", "maximum length"} {
		t.Run(scenario, func(t *testing.T) {
			db, store, _ := authStore(t)

			admin := database.User{Username: "admin", CredentialVersion: 1, RoleID: database.AdminRole}
			if err := db.ORM().Omit("Role").Create(&admin).Error; err != nil {
				t.Fatal(err)
			}

			preferred := "player"
			if scenario == "maximum length" {
				preferred = strings.Repeat("a", limits.UsernameMax)
			}

			existing := database.User{Username: preferred, PasswordHash: "local-password", CredentialVersion: 1, RoleID: database.UserRole}
			if scenario == "case insensitive" {
				existing.Username = strings.ToUpper(preferred)
			}

			if scenario != "available" {
				if err := db.ORM().Omit("Role").Create(&existing).Error; err != nil {
					t.Fatal(err)
				}
			}

			if scenario == "deleted account" {
				if err := db.ORM().Delete(&existing).Error; err != nil {
					t.Fatal(err)
				}
			}

			input := repository.IdentityInput{Subject: "player-subject", Username: preferred, Email: "player@example.test"}

			user, err := oidcLogin(t, store, input)
			if err != nil {
				t.Fatal(err)
			}

			if !utils.IsValidUsername(user.Username) || user.ID == existing.ID || user.PasswordHash != "" || user.RoleID != database.UserRole {
				t.Fatal("invalid provisioned account", user)
			}

			if scenario == "available" {
				if user.Username != preferred {
					t.Fatal("available username received a suffix", user.Username)
				}
			} else {
				base, suffix, found := strings.Cut(user.Username, "-")
				if !found || base == "" || suffix == "" || !strings.HasPrefix(preferred, base) || user.Username == preferred {
					t.Fatal("colliding username did not receive a suffix", user.Username)
				}
			}

			input.Username = "changed"

			repeated, err := oidcLogin(t, store, input)
			if err != nil || repeated.ID != user.ID || repeated.Username != user.Username {
				t.Fatal("existing identity did not retain its username", repeated, err)
			}
		})
	}
}

func TestOIDCUsernameRaceAcrossConnections(t *testing.T) {
	db, first, source := authStore(t)

	admin := database.User{Username: "admin", CredentialVersion: 1, RoleID: database.AdminRole}
	if err := db.ORM().Omit("Role").Create(&admin).Error; err != nil {
		t.Fatal(err)
	}

	secondDB, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = secondDB.Close() }()

	type result struct {
		user database.User
		err  error
	}

	results := make(chan result, 2)
	start := make(chan struct{})

	var wait sync.WaitGroup
	for i, store := range []*repository.AuthRepository{first, repository.NewAuthRepository(secondDB.ORM())} {
		wait.Go(func() {
			<-start

			user, err := oidcLogin(t, store, repository.IdentityInput{Subject: []string{"first", "second"}[i], Username: "player", Email: "player@example.test"})
			results <- result{user: user, err: err}
		})
	}

	close(start)
	wait.Wait()
	close(results)

	usernames := make(map[string]bool)

	for result := range results {
		if result.err != nil {
			t.Fatal(result.err)
		}

		if !utils.IsValidUsername(result.user.Username) || usernames[result.user.Username] {
			t.Fatal("concurrent login reused a username", result.user.Username)
		}

		usernames[result.user.Username] = true
	}

	if len(usernames) != 2 || !usernames["player"] {
		t.Fatal("concurrent logins did not retain one preferred username", usernames)
	}
}

func TestOIDCAutoLinkRejectsUnsafeAccounts(t *testing.T) {
	for _, scenario := range []string{"disabled", "already linked"} {
		t.Run(scenario, func(t *testing.T) {
			db, store, _ := authStore(t)

			user := database.User{Username: "local", Email: "person@example.com", PasswordHash: "encoded", CredentialVersion: 1, RoleID: database.UserRole}
			if scenario == "disabled" {
				user.Disabled = true
			}

			user.OIDCLinkEmail = &user.Email

			if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
				t.Fatal(err)
			}

			if scenario == "already linked" {
				if err := db.ORM().Omit("User").Create(&database.UserIdentity{UserID: user.ID, Provider: "plugin:example.login", Subject: "existing"}).Error; err != nil {
					t.Fatal(err)
				}
			}

			_, err := oidcLoginWithPolicy(t, store, repository.IdentityInput{Subject: "unknown", Username: "new-user", Email: user.Email, EmailVerified: true}, repository.OIDCAccountOptions{AutoLinkEmail: true})
			if !errors.Is(err, repository.ErrAuthentication) && !errors.Is(err, repository.ErrAccessConflict) {
				t.Fatal("unsafe account match was not rejected", err)
			}

			var identities int64
			if err := db.ORM().Model(&database.UserIdentity{}).Where("provider = ?", database.OIDCProvider).Count(&identities).Error; err != nil || identities != 0 {
				t.Fatal("rejected login created an identity", identities, err)
			}
		})
	}
}

func TestOIDCLinkedAdminWhitespaceSubjectWithDisableLocal(t *testing.T) {
	f := setupPush(t)
	ctx, db := t.Context(), f.db.ORM()
	auth := repository.NewAuthRepository(db)
	admin := database.UserIdentity{Provider: database.OIDCProvider, Subject: " \t ", UserID: 1}
	f.must(db.Omit("User").Create(&admin).Error)

	policy := repository.OIDCAccountOptions{DisableLocal: true}
	f.must(auth.PruneLoginProviders(ctx, []string{database.OIDCProvider}, policy.DisableLocal))

	if _, _, err := auth.Session(ctx, "first", f.now); !errors.Is(err, repository.ErrAuthentication) {
		t.Fatal("linked administrator retained local login", err)
	}

	user, err := oidcLoginWithPolicy(t, auth, repository.IdentityInput{Subject: admin.Subject}, policy)
	if err != nil || user.ID != admin.UserID || user.RoleID != database.AdminRole {
		t.Fatal("linked administrator could not sign in with the original OIDC subject", user.ID, err)
	}
}

func TestOIDCLoginRejectsInvalidSubjects(t *testing.T) {
	_, auth, _ := authStore(t)
	for _, subject := range []string{"", "bad\x00subject", strings.Repeat("a", 256)} {
		if _, err := oidcLogin(t, auth, repository.IdentityInput{Subject: subject}); !errors.Is(err, repository.ErrAuthentication) {
			t.Fatalf("subject %q: got %v, want authentication error", subject, err)
		}
	}
}

func TestOIDCLoginAccountPolicy(t *testing.T) {
	f := setupPush(t)
	ctx, db := t.Context(), f.db.ORM()
	auth := repository.NewAuthRepository(db)

	input := repository.IdentityInput{Subject: "admin", Name: "Owner", Picture: "https://example.org/avatar"}
	if _, err := oidcLogin(t, auth, input); !errors.Is(err, repository.ErrEmailRequired) {
		t.Fatal("unlinked account without an email", err)
	}

	f.must(db.Model(&database.User{}).Where("id = ?", 1).Update("oidc_link_email", "owner@example.org").Error)

	input.Email = "owner@EXAMPLE.org"
	input.EmailVerified = true
	policy := repository.OIDCAccountOptions{AutoLinkEmail: true, DisableLocal: true}
	user, err := oidcLoginWithPolicy(t, auth, input, policy)
	f.must(err)

	if user.ID != 1 || user.Email != "owner@example.org" || user.Name != input.Name || user.Picture != input.Picture || !user.OIDCNameManaged || !user.OIDCEmailManaged {
		t.Fatal("native login did not claim and synchronize the reserved profile")
	}

	if _, _, err := auth.Session(ctx, "other", f.now); !errors.Is(err, repository.ErrAuthentication) {
		t.Fatal("native admin did not revoke local sessions", err)
	}

	f.must(db.Delete(&user).Error)

	if _, err := oidcLoginWithPolicy(t, auth, input, policy); !errors.Is(err, repository.ErrAccessNotFound) {
		t.Fatal("missing native account returned the wrong error", err)
	}
}

func TestOIDCLinkRollsBackFailedRotation(t *testing.T) {
	f := setupPush(t)
	ctx := t.Context()
	store := repository.NewAuthRepository(f.db.ORM())
	f.must(f.sub(1, "first", "phone", "a"))

	input := repository.IdentityInput{Subject: "admin", LinkUserID: 1, LinkSessionHash: "first", Email: "provider@example.test", Name: "Provider"}
	// Force the final session insert to conflict with another live login.
	next := database.UserSession{Hash: "other", LastSeenAt: f.now.Unix()}

	authority := repository.NativeOIDCAuthority(repository.OIDCAccountOptions{})
	if _, err := store.CreateIdentitySession(ctx, authority, input, next, time.Now); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatal("expected session hash conflict", err)
	}

	linked, err := store.LinkedProviders(ctx, 1, database.OIDCProvider)
	if err != nil || linked[database.OIDCProvider] {
		t.Fatal("failed rotation left a linked identity", err)
	}

	original, _, err := store.Session(ctx, "first", f.now)
	if err != nil || original.User.Name != "" || original.User.Email != "" || original.User.OIDCNameManaged || original.User.OIDCEmailManaged {
		t.Fatal("failed rotation changed the profile or revoked the original browser", err)
	}

	var sub database.PushSubscription
	f.must(f.db.ORM().Take(&sub, "endpoint = ?", "phone").Error)

	if sub.SessionHash != original.Hash || sub.Provider != "" {
		t.Fatal("failed rotation moved the push registration")
	}

	next.Hash = "rotated"

	login, err := store.CreateIdentitySession(ctx, authority, input, next, time.Now)
	if err != nil || login.User.Email != input.Email || login.Provider != database.OIDCProvider {
		t.Fatal("retry failed to link the original browser", err)
	}

	f.must(f.db.ORM().Take(&sub).Error)

	if sub.SessionHash != login.Hash || sub.Provider != login.Provider {
		t.Fatal("successful rotation did not move the push registration")
	}
}

func TestOIDCAutoLinkRaceAcrossConnections(t *testing.T) {
	testOIDCLinkRaceAcrossConnections(t, false)
}

func TestOIDCExplicitLinkRaceAcrossConnections(t *testing.T) {
	testOIDCLinkRaceAcrossConnections(t, true)
}

func testOIDCLinkRaceAcrossConnections(t *testing.T, explicit bool) {
	t.Helper()
	db, first, source := authStore(t)

	user := database.User{Username: "local", Email: "Élodie@example.com", PasswordHash: "encoded", CredentialVersion: 3, RoleID: database.CreatorRole}

	user.OIDCLinkEmail = &user.Email
	if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	session := database.UserSession{Hash: "link-session", UserID: user.ID, CredentialVersion: user.CredentialVersion, CreatedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix(), LastSeenAt: now.Unix(), StaySignedIn: true}
	if explicit {
		// Each browser has independent permission to link; a successful rotation
		// must not mask a conflict with the other provider subject.
		for _, hash := range []string{"first", "second", session.Hash} {
			login := session

			login.Hash = hash
			if err := db.ORM().Omit("User").Create(&login).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	secondDB, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = secondDB.Close() }()

	second := repository.NewAuthRepository(secondDB.ORM())
	results := make(chan error, 2)
	start := make(chan struct{})

	var wait sync.WaitGroup
	for i, store := range []*repository.AuthRepository{first, second} {
		wait.Add(1)
		go func() {
			defer wait.Done()

			<-start

			input := repository.IdentityInput{Subject: []string{"first", "second"}[i], Username: "unused", Email: "Élodie@EXAMPLE.com", EmailVerified: true}
			if explicit {
				input.LinkUserID, input.CredentialVersion, input.LinkSessionHash = user.ID, user.CredentialVersion, input.Subject
				input.Email = input.Subject + "@example.com"
			}

			linked, err := oidcLoginWithPolicy(t, store, input, repository.OIDCAccountOptions{AutoLinkEmail: !explicit})
			if err == nil && (linked.ID != user.ID || linked.RoleID != user.RoleID || linked.CredentialVersion != user.CredentialVersion || linked.PasswordHash != user.PasswordHash) {
				t.Error("automatic link changed account identity or credentials", linked)
			}

			results <- err
		}()
	}

	close(start)
	wait.Wait()
	close(results)

	var successes, conflicts int

	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, repository.ErrAccessConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}

	if successes != 1 || conflicts != 1 {
		t.Fatal("concurrent identities both claimed the account", successes, conflicts)
	}

	if explicit {
		var identities []database.UserIdentity
		if err := db.ORM().Where("user_id = ?", user.ID).Find(&identities).Error; err != nil || len(identities) != 1 {
			t.Fatal("expected one active identity", identities, err)
		}

		winner := identities[0].Subject

		var stored database.User
		if err := db.ORM().Take(&stored, user.ID).Error; err != nil || stored.Email != winner+"@example.com" {
			t.Fatal("competing subject changed profile", stored.Email, err)
		}

		input := repository.IdentityInput{Subject: winner, LinkUserID: user.ID, LinkSessionHash: session.Hash, CredentialVersion: user.CredentialVersion}
		next := session

		next.Hash = "rotated"

		rotated, err := first.CreateIdentitySession(t.Context(), repository.NativeOIDCAuthority(repository.OIDCAccountOptions{}), input, next, time.Now)
		if err != nil {
			t.Fatal("relinking the same identity failed", err)
		}

		if _, err := oidcLogin(t, first, input); !errors.Is(err, repository.ErrAuthentication) {
			t.Fatal("rotation resurrected revoked session", err)
		}

		if err := db.ORM().Model(&rotated).Update("created_at", now.Add(-limits.RecentAuthenticationWindow).Unix()).Error; err != nil {
			t.Fatal(err)
		}

		input.LinkSessionHash = rotated.Hash
		if _, err := oidcLogin(t, first, input); !errors.Is(err, repository.ErrRecentAuthenticationRequired) {
			t.Fatal("linking with a live but stale login", err)
		}
	}
}
