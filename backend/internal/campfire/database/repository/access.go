package repository

import (
	"context"
	"errors"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Account and access errors distinguish invalid requests from permission failures.
var (
	ErrAccessDenied   = errors.New("you do not have permission for this action")
	ErrEmailRequired  = errors.New("a valid email address is required")
	ErrAccessInput    = errors.New("invalid account, role or server assignment")
	ErrAccessConflict = errors.New("account or role is already in use")
	ErrLastAdmin      = errors.New("at least one enabled administrator is required")
	ErrAccessNotFound = errors.New("account or role not found")
)

// AccessRepository persists account roles, ownership, memberships and provisioning grants.
type AccessRepository struct {
	db            *gorm.DB
	oidcEnabled   bool
	requireOIDC   bool
	autoLinkEmail bool
}

// NewAccessRepository constructs access storage on the panel database.
func NewAccessRepository(db *gorm.DB) *AccessRepository { return &AccessRepository{db: db} }

// WithOIDCPolicy applies native account provisioning and administrator recovery rules.
func (r *AccessRepository) WithOIDCPolicy(enabled, requireOIDC, autoLinkEmail bool) *AccessRepository {
	r.oidcEnabled, r.requireOIDC, r.autoLinkEmail = enabled, requireOIDC, autoLinkEmail
	return r
}

func accessError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrAccessNotFound
	}

	if errors.Is(err, gorm.ErrDuplicatedKey) || errors.Is(err, gorm.ErrForeignKeyViolated) {
		return ErrAccessConflict
	}

	return err
}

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

func removeGrant(query *gorm.DB, grant any, match int64) error {
	result := grantAtLevel(query, match).Delete(grant)
	if match == 0 {
		return result.Error
	}

	return grantWriteResult(result, match)
}

// RemoveServerGrant removes one server access grant.
func (r *AccessRepository) RemoveServerGrant(ctx context.Context, id string, grantID, match int64) error {
	query := r.db.WithContext(ctx).Where("server_id = ? AND id = ?", id, grantID)

	return removeGrant(query, &database.ServerAccessGrant{}, match)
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

// SparkRoles is retained for older API clients; user grants are managed separately.
func (r *AccessRepository) SparkRoles(ctx context.Context, sparkID string) ([]int64, error) {
	ids := []int64{}
	err := r.db.WithContext(ctx).Model(&database.SparkAccessGrant{}).Where("spark_id = ? AND role_id IS NOT NULL", sparkID).Order("role_id").Pluck("role_id", &ids).Error

	return ids, err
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

// SparkGrants lists explicit Spark provisioning grants.
func (r *AccessRepository) SparkGrants(ctx context.Context, id string) ([]database.SparkAccessGrant, error) {
	items := []database.SparkAccessGrant{}
	err := r.db.WithContext(ctx).Preload("User").Preload("Role").Preload("AccessRole.Permissions").Where("spark_id = ?", id).Order("id").Find(&items).Error

	return items, err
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
