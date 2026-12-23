package repository

import (
	"context"

	"campfire/internal/campfire/database"

	"gorm.io/gorm"
)

func identityUsers(tx *gorm.DB, provider string) *gorm.DB {
	return tx.Model(&database.UserIdentity{}).Select("user_id").Where("provider = ?", provider)
}

// HasIdentity reports whether the user has linked this provider.
func (r *AuthRepository) HasIdentity(ctx context.Context, userID int64, provider string) (bool, error) {
	var count int64

	err := r.db.WithContext(ctx).Model(&database.UserIdentity{}).Where("user_id = ? AND provider = ?", userID, provider).Count(&count).Error

	return count > 0, err
}

// HasProviderAdmin checks for an enabled administrator linked to this provider.
func (r *AuthRepository) HasProviderAdmin(ctx context.Context, provider string) (bool, error) {
	var count int64

	err := r.db.WithContext(ctx).Model(&database.User{}).
		Where("role_id = ? AND disabled = ? AND id IN (?)", database.AdminRole, false, identityUsers(r.db, provider)).
		Count(&count).Error

	return count > 0, err
}

// PruneLoginProviders permanently revokes sessions disallowed by the new policy.
func (r *AuthRepository) PruneLoginProviders(ctx context.Context, provider string, disableLocal bool) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return pruneLoginProviders(tx, provider, disableLocal)
	})
}

func pruneLoginProviders(tx *gorm.DB, provider string, disableLocal bool) error {
	predicate := "provider != '' AND provider != ?"
	if disableLocal {
		predicate += " OR provider = ''"
	}

	return revokeSessionBindings(tx, predicate, provider)
}
