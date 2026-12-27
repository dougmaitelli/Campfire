package service

import (
	"context"
	"slices"

	"campfire/internal/campfire/database"
	accessperm "campfire/internal/campfire/permissions"
)

// SparkRoles lists provisioning grants for administrators.
func (s *AccessService) SparkRoles(ctx context.Context, id string) ([]int64, error) {
	return s.store.SparkRoles(ctx, id)
}

// SparkGrants lists explicit Spark provisioning grants.
func (s *AccessService) SparkGrants(ctx context.Context, id string) ([]database.SparkAccessGrant, error) {
	return s.store.SparkGrants(ctx, id)
}

// CanProvision grants creation only on the Spark explicitly assigned to this subject.
func (s *AccessService) CanProvision(ctx context.Context, principal Principal, sparkID string) (bool, error) {
	if principal.Admin {
		return true, nil
	}

	if !principal.tokenAllows(accessperm.ServersCreate) {
		return false, nil
	}

	return s.store.HasSparkGrant(ctx, principal.UserID, principal.RoleID, sparkID)
}

// EffectivePrincipal exposes scoped creation eligibility without granting Spark management.
func (s *AccessService) EffectivePrincipal(ctx context.Context, principal Principal) (Principal, error) {
	if principal.Admin || slices.Contains(principal.Permissions, accessperm.ServersCreate) {
		return principal, nil
	}

	allowed, err := s.store.HasSparkGrant(ctx, principal.UserID, principal.RoleID, "")
	if err == nil && allowed {
		principal.Permissions = append(slices.Clone(principal.Permissions), accessperm.ServersCreate)
	}

	return principal, err
}
