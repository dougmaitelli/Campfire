package repository_test

import (
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
)

func TestVersion15TokenRemainsUnrestricted(t *testing.T) {
	source := testDatabaseSource(t)

	db, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	user := database.User{Username: "automation", CredentialVersion: 1, RoleID: database.UserRole}
	if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	token := database.APIToken{Hash: "existing", UserID: user.ID, CredentialVersion: 1, ExpiresAt: now.Add(time.Hour).Unix()}
	if err := repository.NewAuthRepository(db.ORM()).CreateAPIToken(t.Context(), &token, now); err != nil {
		t.Fatal(err)
	}

	for _, sql := range []string{"DROP TABLE user_ssh_keys", "ALTER TABLE api_tokens DROP COLUMN allowed_ips", "UPDATE schema_migrations SET version=15"} {
		if err := db.ORM().Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	got, err := repository.NewAuthRepository(db.ORM()).APIToken(t.Context(), token.Hash, now, "[2001:db8::1]:9999")
	if err != nil || got.ID != token.ID || len(got.AllowedIPs) != 0 {
		t.Fatal("existing credential failed after upgrade", err)
	}
}
