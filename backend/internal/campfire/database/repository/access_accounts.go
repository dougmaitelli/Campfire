package repository

import (
	"context"

	"campfire/internal/campfire/database"

	"gorm.io/gorm"
)

// Users returns public account metadata; password hashes are excluded by JSON tags.
func (r *AccessRepository) Users(ctx context.Context) ([]database.User, error) {
	users := []database.User{}
	err := r.db.WithContext(ctx).Preload("Role").Order("username").Find(&users).Error

	return users, err
}

// User loads an account and role.
func (r *AccessRepository) User(ctx context.Context, id int64) (database.User, error) {
	var user database.User

	err := r.db.WithContext(ctx).Preload("Role").Take(&user, id).Error

	return user, accessError(err)
}

// CreateUser adds an account after verifying the role scope.
func (r *AccessRepository) CreateUser(ctx context.Context, user *database.User) error {
	return accessError(database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var role database.Role
		if err := tx.Where("id = ? AND scope = 'platform'", user.RoleID).Take(&role).Error; err != nil {
			return ErrAccessInput
		}

		if user.OIDCLinkEmail != nil {
			if err := r.checkOIDCLinkEmail(tx, *user.OIDCLinkEmail); err != nil {
				return err
			}
		}

		return tx.Omit("Role").Create(user).Error
	}))
}

func (r *AccessRepository) guardAdminRemoval(tx *gorm.DB, user database.User, roleID int64, disabled bool) error {
	if user.RoleID != database.AdminRole || user.Disabled || roleID == database.AdminRole && !disabled {
		return nil
	}

	var requireOIDC bool
	if r.requireOIDC {
		ready, err := NewAuthRepository(tx).HasProviderAdmin(tx.Statement.Context, database.OIDCProvider)
		if err != nil {
			return err
		}

		requireOIDC = ready
	}

	// Optional external providers must never be the only administrator recovery path.
	query := tx.Model(&database.User{}).Where("role_id = ? AND disabled = false AND id != ?", database.AdminRole, user.ID)

	switch {
	case requireOIDC:
		query = query.Where("id IN (?)", identityUsers(tx, database.OIDCProvider))
	case r.oidcEnabled:
		query = query.Where("(password_hash <> '' OR id IN (?))", identityUsers(tx, database.OIDCProvider))
	default:
		query = query.Where("password_hash <> ''")
	}

	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}

	if count == 0 {
		return ErrLastAdmin
	}

	return revokeApprovedLogins(tx, user.ID)
}

// UserUpdate contains validated admin edits and the acting session's restriction.
type UserUpdate struct {
	RoleID       *int64
	Disabled     *bool
	Name, Email  *string
	PasswordHash string
	StaleSession bool
}

// UpdateUser revokes that account's sessions when its credentials or role change.
func (r *AccessRepository) UpdateUser(ctx context.Context, id int64, input UserUpdate) error {
	return accessError(database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var user database.User
		if err := tx.Take(&user, id).Error; err != nil {
			return err
		}

		nextRole, nextDisabled := user.RoleID, user.Disabled

		if input.RoleID != nil {
			var role database.Role
			if err := tx.Where("id = ? AND scope = 'platform'", *input.RoleID).Take(&role).Error; err != nil {
				return ErrAccessInput
			}

			nextRole = *input.RoleID
		}

		if input.Disabled != nil {
			nextDisabled = *input.Disabled
		}

		updates, err := profileUpdates(user, input.Name, input.Email, true)
		if err != nil {
			return err
		}

		// A full form can resubmit unchanged fields. Compare under the write
		// transaction because an admin email edit also authorizes OIDC linking.
		credentialsChanged := user.RoleID != nextRole || user.Disabled != nextDisabled || input.PasswordHash != ""
		if input.StaleSession && (credentialsChanged || updates["email"] != nil) {
			return ErrRecentAuthenticationRequired
		}

		if err := r.guardAdminRemoval(tx, user, nextRole, nextDisabled); err != nil {
			return err
		}

		if address, assigned := updates["oidc_link_email"].(string); assigned {
			if err := r.checkOIDCLinkEmail(tx, address); err != nil {
				return err
			}
		}

		if !credentialsChanged {
			if len(updates) == 0 {
				return nil
			}

			return tx.Model(&user).Updates(updates).Error
		}

		if input.RoleID != nil {
			updates["role_id"] = nextRole
		}

		if input.Disabled != nil {
			updates["disabled"] = nextDisabled
		}

		updates["credential_version"] = gorm.Expr("credential_version + 1")

		if input.PasswordHash != "" {
			updates["password_hash"] = input.PasswordHash
		}

		// Promotion or re-enabling can make an existing OIDC link the first
		// usable administrator login, just like linking an active admin.
		becameAdmin := nextRole == database.AdminRole && !nextDisabled && (user.RoleID != database.AdminRole || user.Disabled)
		if err := tx.Model(&user).Updates(updates).Error; err != nil {
			return err
		}

		if r.requireOIDC && becameAdmin {
			if err := revokeLocalIfOIDCReady(tx); err != nil {
				return err
			}
		}

		return revokeSessionBindings(tx, "user_id = ?", id)
	}))
}

// DeleteUser preserves owned servers and prevents losing the last enabled admin.
func (r *AccessRepository) DeleteUser(ctx context.Context, id int64) error {
	return accessError(database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var user database.User
		if err := tx.Take(&user, id).Error; err != nil {
			return err
		}

		if err := r.guardAdminRemoval(tx, user, 0, true); err != nil {
			return err
		}

		var owned int64
		if err := tx.Model(&database.Server{}).Where("owner_user_id = ?", id).Count(&owned).Error; err != nil {
			return err
		}

		if owned != 0 {
			return ErrAccessConflict
		}

		if err := tx.Model(&user).Updates(map[string]any{"disabled": true, "oidc_link_email": nil, "password_hash": "", "credential_version": gorm.Expr("credential_version + 1")}).Error; err != nil {
			return err
		}

		for _, record := range []any{&database.UserSession{}, &database.PushSubscription{}, &database.UserMFA{}, &database.APIToken{}, &database.UserSSHKey{}, &database.ServerAccessGrant{}, &database.SparkAccessGrant{}, &database.NotificationRecipient{}} {
			if err := tx.Where("user_id = ?", id).Delete(record).Error; err != nil {
				return err
			}
		}

		if err := pauseSchedules(tx.Where("run_as_user_id = ?", id)); err != nil {
			return err
		}

		return tx.Delete(&user).Error
	}))
}
