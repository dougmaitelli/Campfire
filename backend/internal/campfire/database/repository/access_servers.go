package repository

import (
	"context"
	"errors"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

// Owner returns the account referenced directly by the server.
func (r *AccessRepository) Owner(ctx context.Context, serverID string) (*database.User, error) {
	var user database.User

	err := r.db.WithContext(ctx).Preload("Role").Joins("JOIN servers ON servers.owner_user_id = users.id").Where("servers.id = ?", serverID).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}

	return &user, err
}

func visibleServers(tx *gorm.DB, userID int64) *gorm.DB {
	return authorizedServers(tx.Model(&database.Server{}), userID, false).Select("servers.id")
}

// VisibleServerOwners loads just the inventory keys needed for batched access checks.
func (r *AccessRepository) VisibleServerOwners(ctx context.Context, userID int64, serverID string) ([]model.Server, error) {
	query := visibleServers(r.db.WithContext(ctx), userID)
	if serverID != "" {
		query = query.Where("servers.id = ?", serverID)
	}

	var rows []struct {
		ID          string
		OwnerUserID int64
	}
	if err := query.Select("servers.id, servers.owner_user_id").Find(&rows).Error; err != nil {
		return nil, err
	}

	servers := make([]model.Server, len(rows))
	for i, row := range rows {
		servers[i].ID = row.ID
		servers[i].OwnerUserID = row.OwnerUserID
	}

	return servers, nil
}

// ServerSummary is the inventory projection; runtime status comes from the panel cache.
type ServerSummary struct {
	ID      string             `json:"id"`
	Name    string             `json:"name"`
	SparkID string             `json:"-"`
	Status  model.RuntimeState `json:"status"`
}

// ServerSummaryPage resolves the owner role, count and rows from the same access snapshot.
func (r *AccessRepository) ServerSummaryPage(ctx context.Context, userID int64, admin bool, ownerCanView func(database.Role) bool, request pagination.Request) (pagination.Page[ServerSummary], error) {
	page := pagination.New[ServerSummary](nil, request, 0)
	err := database.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		role, err := NewAccessRepository(tx).Role(ctx, database.OwnerRole)
		if err != nil {
			return err
		}

		query := authorizedServers(tx.Table("servers"), userID, admin)
		if !ownerCanView(role) {
			if admin {
				return nil
			}
			// Ownership takes precedence over a member grant on the same server.
			query = query.Where("(servers.owner_user_id IS NULL OR servers.owner_user_id <> ?)", userID)
		}

		page, err = pagination.Read[ServerSummary](query.Select("servers.id, servers.name, servers.spark_id").Order("servers.created_at, servers.id"), request)

		return err
	})

	return page, err
}

// Members lists explicit server grants.
func (r *AccessRepository) Members(ctx context.Context, serverID string) ([]database.ServerAccessGrant, error) {
	items := []database.ServerAccessGrant{}
	err := r.db.WithContext(ctx).Preload("User").Preload("Role").Preload("AccessRole.Permissions").Where("server_id = ?", serverID).Order("id").Find(&items).Error

	return items, err
}

// withMemberGrants joins role_permissions to the active user's direct and account-role grants.
func withMemberGrants(tx *gorm.DB, userID int64) *gorm.DB {
	return tx.
		Joins("JOIN server_access_grants ON server_access_grants.access_role_id = role_permissions.role_id").
		Joins("JOIN users ON users.id = ? AND users.deleted_at IS NULL AND users.disabled = false AND (server_access_grants.user_id = users.id OR server_access_grants.role_id = users.role_id)", userID)
}

// MemberRole combines direct user grants and grants to the user's current account role.
func (r *AccessRepository) MemberRole(ctx context.Context, serverID string, userID int64) (database.Role, error) {
	permissions := []database.RolePermission{}
	err := withMemberGrants(r.db.WithContext(ctx).Model(&database.RolePermission{}), userID).
		Where("server_access_grants.server_id = ?", serverID).Distinct("role_permissions.permission").Find(&permissions).Error

	return database.Role{Permissions: permissions}, err
}

// MemberPermissions loads direct and account-role grants in bounded batches.
func (r *AccessRepository) MemberPermissions(ctx context.Context, userID int64, ids []string) (map[string][]model.PermissionID, error) {
	result := make(map[string][]model.PermissionID, len(ids))

	const batchSize = 500
	for start := 0; start < len(ids); start += batchSize {
		var rows []struct {
			ServerID   string
			Permission model.PermissionID
		}

		err := withMemberGrants(r.db.WithContext(ctx).Table("role_permissions"), userID).
			Where("server_access_grants.server_id IN ?", ids[start:min(start+batchSize, len(ids))]).
			Distinct("server_access_grants.server_id", "role_permissions.permission").Scan(&rows).Error
		if err != nil {
			return nil, err
		}

		for _, row := range rows {
			result[row.ServerID] = append(result[row.ServerID], row.Permission)
		}
	}

	return result, nil
}

// TransferOwner changes ownership and clears the new owner's redundant grant.
func (r *AccessRepository) TransferOwner(ctx context.Context, serverID string, userID int64) error {
	return accessError(database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var user database.User
		if err := tx.Where("id = ? AND disabled = false", userID).Take(&user).Error; err != nil {
			return ErrAccessInput
		}

		result := tx.Model(&database.Server{}).Where("id = ?", serverID).Update("owner_user_id", userID)
		if result.Error != nil {
			return result.Error
		}

		if result.RowsAffected != 1 {
			return ErrAccessNotFound
		}

		return tx.Where("server_id = ? AND user_id = ?", serverID, userID).Delete(&database.ServerAccessGrant{}).Error
	}))
}
