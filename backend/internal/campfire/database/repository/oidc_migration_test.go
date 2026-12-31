package repository_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"

	"gorm.io/gorm"
)

func legacyIdentities(t *testing.T, db *gorm.DB, version int) {
	t.Helper()

	if err := db.Migrator().DropTable(&database.UserIdentity{}); err != nil {
		t.Fatal(err)
	}

	if err := db.Exec(`CREATE TABLE oidc_identities (
		issuer TEXT NOT NULL, subject TEXT NOT NULL, user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		PRIMARY KEY (issuer, subject))`).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Exec("UPDATE schema_migrations SET version = ?", version).Error; err != nil {
		t.Fatal(err)
	}
}

func TestUserIdentityUpgrade(t *testing.T) {
	db, _, path := authStore(t)
	legacyIdentities(t, db.ORM(), 34)

	const issuer = "https://old.example.com"

	user := database.User{Username: "existing", RoleID: database.AdminRole, CredentialVersion: 3}
	if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("INSERT INTO oidc_identities VALUES (?, 'stable', ?)", issuer, user.ID).Error; err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	for hash, provider := range map[string]string{"local": "", "external": issuer} {
		session := database.UserSession{Hash: hash, UserID: user.ID, Provider: provider, CredentialVersion: 3, LastSeenAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
		sub := database.PushSubscription{SessionHash: hash, EndpointDigest: hash, UserID: user.ID, Provider: provider, CredentialVersion: 3}

		for _, record := range []any{&session, &sub} {
			if err := db.ORM().Omit("User").Create(record).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	upgraded, err := database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()

	if upgraded.ORM().Migrator().HasTable("oidc_identities") {
		t.Fatal("legacy identity table survived upgrade")
	}

	store := repository.NewAuthRepository(upgraded.ORM())

	linked, err := oidcLogin(t, store, repository.IdentityInput{Subject: "stable"})
	if err != nil || linked.ID != user.ID {
		t.Fatal("lost existing account", linked.ID, err)
	}

	var identity database.UserIdentity
	if err := upgraded.ORM().Take(&identity, "user_id = ?", user.ID).Error; err != nil || identity.CreatedAt != 0 || identity.Provider != database.OIDCProvider {
		t.Fatal("repeated login changed the migrated link", identity, err)
	}

	for hash, provider := range map[string]string{"local": "", "external": database.OIDCProvider} {
		session, _, err := store.Session(t.Context(), hash, now)
		if err != nil || session.Provider != provider || session.UserID != user.ID {
			t.Fatal("session lost its provider", hash, err)
		}

		var sub database.PushSubscription
		if err := upgraded.ORM().Take(&sub, "hash = ?", hash).Error; err != nil || sub.Provider != provider || sub.UserID != user.ID {
			t.Fatal("push subscription lost its provider", hash, err)
		}
	}
}

func TestUserIdentityRejectsMissingUniquenessIndex(t *testing.T) {
	db, _, path := authStore(t)
	if err := db.ORM().Migrator().DropIndex(&database.UserIdentity{}, "uidx_user_identities_user_provider"); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.Open(t.Context(), path)
	if err == nil {
		_ = reopened.Close()

		t.Fatal("opened a database without user/provider uniqueness")
	}

	if !strings.Contains(err.Error(), "uidx_user_identities_user_provider") {
		t.Fatal("missing index was not identified", err)
	}
}

func TestUserIdentityUpgradeRejectsMultipleIssuers(t *testing.T) {
	db, _, path := authStore(t)
	legacyIdentities(t, db.ORM(), 34)

	for _, name := range []string{"first", "second"} {
		user := database.User{Username: name, RoleID: database.UserRole}
		if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
			t.Fatal(err)
		}

		if err := db.ORM().Exec("INSERT INTO oidc_identities VALUES (?, ?, ?)", "https://"+name+".example.com", name, user.ID).Error; err != nil {
			t.Fatal(err)
		}
	}

	if _, err := database.Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), "multiple OIDC issuers") {
		t.Fatal("silently merged separate identity authorities", err)
	}

	var count int64
	if err := db.ORM().Table("oidc_identities").Count(&count).Error; err != nil || count != 2 || db.ORM().Migrator().HasTable(&database.UserIdentity{}) {
		t.Fatal("upgrade did not roll back", count, err)
	}
}

func TestUpgradeAddsOIDCLinkEmail(t *testing.T) {
	for _, version := range []int{11, 12} {
		t.Run(strconv.Itoa(version), func(t *testing.T) { testOIDCLinkUpgrade(t, version) })
	}
}

func testOIDCLinkUpgrade(t *testing.T, version int) {
	t.Helper()
	path := testDatabaseSource(t)

	db, err := database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	user := database.User{Username: "existing", Email: "owner@example.com", PasswordHash: "preserved", CredentialVersion: 3, RoleID: database.UserRole}
	if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	legacyIdentities(t, db.ORM(), version)

	if err := db.ORM().Exec("INSERT INTO oidc_identities VALUES ('issuer', 'existing', ?)", user.ID).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Migrator().DropIndex(&database.User{}, "uidx_users_oidc_link_email"); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("ALTER TABLE users DROP COLUMN oidc_link_email").Error; err != nil {
		t.Fatal(err)
	}

	if version == 12 {
		for _, statement := range []string{"CREATE TABLE email_tokens (hash TEXT PRIMARY KEY)", "CREATE TABLE verified_emails (user_id BIGINT PRIMARY KEY)"} {
			if err := db.ORM().Exec(statement).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		db, err = database.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}

		var upgraded int
		if err := db.ORM().Table("schema_migrations").Select("version").Scan(&upgraded).Error; err != nil || upgraded < 12 {
			t.Fatal("missing OIDC link upgrade", upgraded, err)
		}

		if db.ORM().Migrator().HasTable("email_tokens") || db.ORM().Migrator().HasTable("verified_emails") {
			t.Fatal("deprecated account-email tables survived upgrade")
		}

		var saved database.User
		if err := db.ORM().Take(&saved, user.ID).Error; err != nil || saved.OIDCLinkEmail != nil || saved.Email != user.Email || saved.PasswordHash != user.PasswordHash {
			t.Fatal("account changed", err)
		}

		if !saved.OIDCNameManaged || !saved.OIDCEmailManaged {
			t.Fatal("legacy OIDC link did not protect its profile")
		}

		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDuplicateLegacyOIDCSubjectsRequireExplicitSelection(t *testing.T) {
	path := testDatabaseSource(t)

	db, err := database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	user := database.User{Username: "existing", RoleID: database.UserRole}
	if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	legacyIdentities(t, db.ORM(), 12)

	if err := db.ORM().Exec("INSERT INTO oidc_identities VALUES ('provider', 'keep', ?), ('provider', 'retire', ?)", user.ID, user.ID).Error; err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	if _, err := database.Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), "multiple OIDC subjects") {
		t.Fatal("ambiguous upgrade should identify duplicate links", err)
	}

	var count int64
	if err := db.ORM().Table("oidc_identities").Count(&count).Error; err != nil || count != 2 {
		t.Fatal("upgrade changed ambiguous identities", count, err)
	}

	now := time.Now()
	store := repository.NewAuthRepository(db.ORM())
	session := database.UserSession{UserID: user.ID, Provider: "provider", CredentialVersion: user.CredentialVersion, Hash: "old-session", LastSeenAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}

	token := database.APIToken{UserID: user.ID, CredentialVersion: user.CredentialVersion, Hash: "old-token", ExpiresAt: session.ExpiresAt}

	// Seed the historical issuer directly; password login cannot mint an external session.
	if err := db.ORM().Omit("User").Create(&session).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.CreateAPIToken(t.Context(), &token, now); err != nil {
		t.Fatal(err)
	}

	if err := database.Transaction(db.ORM(), func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM oidc_identities WHERE user_id = ? AND issuer = 'provider' AND subject = 'retire'", user.ID).Error; err != nil {
			return err
		}

		return tx.Model(&user).Update("credential_version", gorm.Expr("credential_version + 1")).Error
	}); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = upgraded.Close() }()

	store = repository.NewAuthRepository(upgraded.ORM())
	if _, _, err := store.Session(t.Context(), session.Hash, now); !errors.Is(err, repository.ErrAuthentication) {
		t.Fatal("session survived duplicate identity repair", err)
	}

	if _, err := store.APIToken(t.Context(), token.Hash, now, "127.0.0.1:1234"); !errors.Is(err, repository.ErrAuthentication) {
		t.Fatal("API token survived duplicate identity repair", err)
	}

	if err := upgraded.ORM().Omit("User").Create(&database.UserIdentity{Provider: database.OIDCProvider, UserID: user.ID, Subject: "retire"}).Error; !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatal("upgrade allowed a second subject for the same user and provider", err)
	}
}
