package repository

import (
	"context"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/limits"

	"gorm.io/gorm"
)

// Sessions returns only unexpired sessions for the account's current credentials.
func (r *AuthRepository) Sessions(ctx context.Context, current database.UserSession, now time.Time) ([]database.UserSession, error) {
	sessions := make([]database.UserSession, 0)
	err := r.db.WithContext(ctx).Where("user_id = ? AND credential_version = ? AND expires_at > ? AND last_seen_at > ?", current.UserID, current.CredentialVersion, now.Unix(), now.Add(-limits.SessionIdleTimeout).Unix()).Order("last_seen_at DESC, hash").Find(&sessions).Error

	return sessions, err
}

// RevokeOwnedSession scopes deletion to the authenticated account.
func (r *AuthRepository) RevokeOwnedSession(ctx context.Context, userID int64, hash string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return revokeSessionBindings(tx, "user_id = ? AND hash = ?", userID, hash)
	})
}

// RevokeOtherSessions preserves this browser while removing the account's other logins.
func (r *AuthRepository) RevokeOtherSessions(ctx context.Context, current database.UserSession) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return revokeSessionBindings(tx, "user_id = ? AND hash <> ?", current.UserID, current.Hash)
	})
}

// Explicit revocation must remove installations even after cookie expiry has
// pruned the login row. Both tables carry the original hash, provider and user.
func revokeSessionBindings(tx *gorm.DB, predicate string, args ...any) error {
	for _, table := range []any{&database.PushSubscription{}, &database.UserSession{}} {
		if err := tx.Where(predicate, args...).Delete(table).Error; err != nil {
			return err
		}
	}

	return nil
}
