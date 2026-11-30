package repository

import (
	"context"
	"errors"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/validation"

	"gorm.io/gorm"
)

// SSHAccount checks the active account and its registered key on each use.
func (r *AuthRepository) SSHAccount(ctx context.Context, username, fingerprint string) (database.User, error) {
	db := r.db.WithContext(ctx)
	binding := db.Model(&database.UserSSHKey{}).Select("1").Where("user_id = users.id AND fingerprint = ?", fingerprint)

	var user database.User

	err := db.Preload("Role.Permissions").Where("lower(username) = lower(?) AND disabled = ? AND EXISTS (?)", username, false, binding).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return database.User{}, ErrAuthentication
	}

	return user, err
}

// SSHKeys lists only the supplied account’s key metadata.
func (r *AuthRepository) SSHKeys(ctx context.Context, userID int64) ([]database.UserSSHKey, error) {
	items := []database.UserSSHKey{}
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("id ASC").Find(&items).Error

	return items, err
}

// AddSSHKey checks the credential generation and enforces the per-account limit atomically.
func (r *AuthRepository) AddSSHKey(ctx context.Context, key *database.UserSSHKey, version int64) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var user database.User
		if err := tx.Where("disabled = ? AND credential_version = ?", false, version).Take(&user, key.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAuthentication
			}

			return err
		}

		var count int64
		if err := tx.Model(&database.UserSSHKey{}).Where("user_id = ?", user.ID).Count(&count).Error; err != nil {
			return err
		}

		if count >= 32 {
			return validation.Detail(ErrAccessConflict, "A profile can have at most 32 SSH keys.")
		}

		err := tx.Omit("User").Create(key).Error
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return validation.Detail(ErrAccessConflict, "This SSH key is already registered on your profile.")
		}

		return err
	})
}

// RevokeSSHKey deletes a binding only when the requesting user owns it.
func (r *AuthRepository) RevokeSSHKey(ctx context.Context, userID, id int64) error {
	result := r.db.WithContext(ctx).Where("user_id = ? AND id = ?", userID, id).Delete(&database.UserSSHKey{})
	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected != 1 {
		return ErrAccessNotFound
	}

	return nil
}
