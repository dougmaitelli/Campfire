package repository

import (
	"context"

	"campfire/internal/campfire/database"

	"gorm.io/gorm"
)

// Roles returns the permission definitions, including built-ins.
func (r *AccessRepository) Roles(ctx context.Context) ([]database.Role, error) {
	roles := []database.Role{}
	err := r.db.WithContext(ctx).Preload("Permissions").Order("id").Find(&roles).Error

	return roles, err
}

// Role loads the current permission set.
func (r *AccessRepository) Role(ctx context.Context, id int64) (database.Role, error) {
	var role database.Role

	err := r.db.WithContext(ctx).Preload("Permissions").Take(&role, id).Error

	return role, accessError(err)
}

// SaveRole replaces a custom role's permissions atomically.
func (r *AccessRepository) SaveRole(ctx context.Context, role *database.Role) error {
	return accessError(database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if role.ID != 0 {
			var current database.Role
			if err := tx.Take(&current, role.ID).Error; err != nil {
				return err
			}

			if current.Builtin || current.Scope != role.Scope {
				return ErrAccessDenied
			}

			if err := tx.Model(&current).Update("name", role.Name).Error; err != nil {
				return err
			}

			if err := tx.Where("role_id = ?", role.ID).Delete(&database.RolePermission{}).Error; err != nil {
				return err
			}
		} else if err := tx.Omit("Permissions").Create(role).Error; err != nil {
			return err
		}

		for _, permission := range role.Permissions {
			permission.RoleID = role.ID
			if err := tx.Create(&permission).Error; err != nil {
				return err
			}
		}

		return nil
	}))
}

// DeleteRole rejects built-in or referenced roles.
func (r *AccessRepository) DeleteRole(ctx context.Context, id int64) error {
	return accessError(database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var role database.Role
		if err := tx.Take(&role, id).Error; err != nil {
			return err
		}

		if role.Builtin {
			return ErrAccessDenied
		}

		var users, members int64
		if err := tx.Unscoped().Model(&database.User{}).Where("role_id = ?", id).Count(&users).Error; err != nil {
			return err
		}

		if err := tx.Model(&database.ServerAccessGrant{}).Where("access_role_id = ?", id).Count(&members).Error; err != nil {
			return err
		}

		if users != 0 || members != 0 {
			return ErrAccessConflict
		}

		return tx.Delete(&role).Error
	}))
}
