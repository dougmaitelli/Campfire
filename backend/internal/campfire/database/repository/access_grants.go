package repository

import (
	"context"

	"campfire/internal/campfire/database"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func validateGrantSubject(tx *gorm.DB, userID, roleID *int64) error {
	if (userID == nil) == (roleID == nil) {
		return ErrAccessInput
	}

	if userID != nil {
		var count int64
		if err := tx.Model(&database.User{}).Where("id = ? AND disabled = false", *userID).Count(&count).Error; err != nil {
			return err
		}

		if count != 1 {
			return ErrAccessInput
		}
	} else {
		var count int64
		if err := tx.Model(&database.Role{}).Where("id = ? AND scope = 'platform'", *roleID).Count(&count).Error; err != nil {
			return err
		}

		if count != 1 {
			return ErrAccessInput
		}
	}

	return nil
}

func grantAtLevel(query *gorm.DB, match int64) *gorm.DB {
	if match != 0 {
		return query.Where("access_role_id = ?", match)
	}

	return query
}

func grantWriteResult(result *gorm.DB, match int64) error {
	if result.Error != nil {
		return accessError(result.Error)
	}

	if result.RowsAffected == 0 {
		if match != 0 {
			return ErrAccessConflict
		}

		return ErrAccessNotFound
	}

	return nil
}

func removeGrant(query *gorm.DB, grant any, match int64) error {
	result := grantAtLevel(query, match).Delete(grant)
	if match == 0 {
		return result.Error
	}

	return grantWriteResult(result, match)
}

func validateServerGrant(tx *gorm.DB, grant database.ServerAccessGrant) error {
	if err := validateGrantSubject(tx, grant.UserID, grant.RoleID); err != nil {
		return err
	}

	var level database.Role
	if err := tx.Where("id = ? AND scope = 'server'", grant.AccessRoleID).Take(&level).Error; err != nil || level.ID == database.OwnerRole {
		return ErrAccessInput
	}

	if grant.UserID != nil {
		var count int64
		if err := tx.Model(&database.Server{}).Where("id = ? AND owner_user_id = ?", grant.ServerID, *grant.UserID).Count(&count).Error; err != nil {
			return err
		}

		if count > 0 {
			return ErrAccessInput
		}
	}

	return nil
}

// SetMember preserves the legacy /members upsert for direct users.
func (r *AccessRepository) SetMember(ctx context.Context, serverID string, userID, level int64) error {
	grant := database.ServerAccessGrant{ServerID: serverID, UserID: &userID, AccessRoleID: level}
	_, err := r.insertServerGrant(ctx, grant, clause.OnConflict{
		Columns:   []clause.Column{{Name: "server_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"access_role_id"}),
	})

	return err
}

// CreateServerGrant adds a new subject without replacing existing access.
func (r *AccessRepository) CreateServerGrant(ctx context.Context, grant database.ServerAccessGrant) (int64, error) {
	return r.insertServerGrant(ctx, grant)
}

func (r *AccessRepository) insertServerGrant(ctx context.Context, grant database.ServerAccessGrant, options ...clause.Expression) (int64, error) {
	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := validateServerGrant(tx, grant); err != nil {
			return err
		}

		return tx.Clauses(options...).Omit("Server", "User", "Role", "AccessRole").Create(&grant).Error
	})
	if err != nil {
		return 0, accessError(err)
	}

	return grant.ID, nil
}

// RemoveMember removes a legacy direct user grant.
func (r *AccessRepository) RemoveMember(ctx context.Context, id string, userID int64) error {
	return r.db.WithContext(ctx).Where("server_id = ? AND user_id = ?", id, userID).Delete(&database.ServerAccessGrant{}).Error
}

// UpdateServerGrant changes only the level of an existing grant on this server.
func (r *AccessRepository) UpdateServerGrant(ctx context.Context, id string, grantID, level, match int64) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var grant database.ServerAccessGrant

		query := tx.Where("server_id = ? AND id = ?", id, grantID)
		if err := grantWriteResult(grantAtLevel(query, match).Find(&grant), match); err != nil {
			return err
		}

		grant.AccessRoleID = level
		if err := validateServerGrant(tx, grant); err != nil {
			return err
		}

		return grantWriteResult(grantAtLevel(tx.Model(&grant), match).Update("access_role_id", level), match)
	})
}

// RemoveServerGrant removes one server access grant.
func (r *AccessRepository) RemoveServerGrant(ctx context.Context, id string, grantID, match int64) error {
	query := r.db.WithContext(ctx).Where("server_id = ? AND id = ?", id, grantID)

	return removeGrant(query, &database.ServerAccessGrant{}, match)
}

// SetSparkRoles replaces account role grants while retaining direct user grants.
func (r *AccessRepository) SetSparkRoles(ctx context.Context, sparkID string, ids []int64) error {
	return accessError(database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var spark database.Spark
		if err := tx.Take(&spark, "id = ?", sparkID).Error; err != nil {
			return err
		}

		if err := tx.Where("spark_id = ? AND role_id IS NOT NULL", sparkID).Delete(&database.SparkAccessGrant{}).Error; err != nil {
			return err
		}

		seen := map[int64]bool{}
		for _, id := range ids {
			if seen[id] {
				continue
			}

			seen[id] = true
			if err := validateGrantSubject(tx, nil, &id); err != nil {
				return err
			}

			if id == database.AdminRole {
				return ErrAccessInput
			}

			if err := tx.Omit("Spark", "User", "Role", "AccessRole").Create(&database.SparkAccessGrant{SparkID: sparkID, RoleID: &id, AccessRoleID: database.CreatorRole}).Error; err != nil {
				return err
			}
		}

		return nil
	}))
}

// CreateSparkGrant grants server creation to a new subject on a Spark.
func (r *AccessRepository) CreateSparkGrant(ctx context.Context, grant database.SparkAccessGrant) (int64, error) {
	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := validateGrantSubject(tx, grant.UserID, grant.RoleID); err != nil {
			return err
		}

		grant.AccessRoleID = database.CreatorRole

		return tx.Omit("Spark", "User", "Role", "AccessRole").Create(&grant).Error
	})
	if err != nil {
		return 0, accessError(err)
	}

	return grant.ID, nil
}

// UpdateSparkGrant sets the provisioning level without creating a missing grant.
func (r *AccessRepository) UpdateSparkGrant(ctx context.Context, id string, grantID, level, match int64) error {
	if level != database.CreatorRole {
		return ErrAccessInput
	}

	query := r.db.WithContext(ctx).Model(&database.SparkAccessGrant{}).Where("spark_id = ? AND id = ?", id, grantID)

	return grantWriteResult(grantAtLevel(query, match).Update("access_role_id", level), match)
}

// RemoveSparkGrant revokes one Spark provisioning grant.
func (r *AccessRepository) RemoveSparkGrant(ctx context.Context, id string, grantID, match int64) error {
	query := r.db.WithContext(ctx).Where("spark_id = ? AND id = ?", id, grantID)

	return removeGrant(query, &database.SparkAccessGrant{}, match)
}
