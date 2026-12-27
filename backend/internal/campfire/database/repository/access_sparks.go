package repository

import (
	"context"

	"campfire/internal/campfire/database"

	"gorm.io/gorm"
)

// SparkRoles is retained for older API clients; user grants are managed separately.
func (r *AccessRepository) SparkRoles(ctx context.Context, sparkID string) ([]int64, error) {
	ids := []int64{}
	err := r.db.WithContext(ctx).Model(&database.SparkAccessGrant{}).Where("spark_id = ? AND role_id IS NOT NULL", sparkID).Order("role_id").Pluck("role_id", &ids).Error

	return ids, err
}

// SparkGrants lists explicit Spark provisioning grants.
func (r *AccessRepository) SparkGrants(ctx context.Context, id string) ([]database.SparkAccessGrant, error) {
	items := []database.SparkAccessGrant{}
	err := r.db.WithContext(ctx).Preload("User").Preload("Role").Preload("AccessRole.Permissions").Where("spark_id = ?", id).Order("id").Find(&items).Error

	return items, err
}

// HasSparkGrant checks current assignments; an empty Spark ID checks any eligible Spark.
func (r *AccessRepository) HasSparkGrant(ctx context.Context, userID, roleID int64, sparkID string) (bool, error) {
	var count int64

	query := eligibleSparks(r.db.WithContext(ctx), userID, roleID, false)
	if sparkID != "" {
		query = query.Where("sparks.id = ?", sparkID)
	}

	err := query.Count(&count).Error

	return count > 0, err
}

func eligibleSparks(tx *gorm.DB, userID, roleID int64, admin bool) *gorm.DB {
	query := tx.Model(&database.Spark{}).Where("sparks.disabled = false")
	if admin {
		return query
	}

	grants := tx.Model(&database.SparkAccessGrant{}).Select("spark_id").
		Joins("JOIN users ON users.id = ? AND users.deleted_at IS NULL AND users.disabled = false", userID).
		Where("spark_access_grants.user_id = ? OR spark_access_grants.role_id = ?", userID, roleID)

	return query.Where("sparks.id IN (?)", grants)
}
