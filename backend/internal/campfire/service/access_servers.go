package service

import (
	"context"
	"slices"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

// ServerPermissions calculates effective access from ownership or a current membership.
func (s *AccessService) ServerPermissions(ctx context.Context, principal Principal, id string) ([]model.PermissionID, error) {
	owner, err := s.store.Owner(ctx, id)
	if err != nil {
		return nil, err
	}

	if principal.Admin || owner != nil && owner.ID == principal.UserID {
		role, err := s.store.Role(ctx, database.OwnerRole)
		return principal.restrictServer(roleActions(role)), err
	}

	role, err := s.store.MemberRole(ctx, id, principal.UserID)

	return principal.restrictServer(roleActions(role)), err
}

// IndependentBackupPermissions authorizes archive custody without inventing a
// server membership. Uploaded archives belong to their uploader; detached server
// archives with no personal owner are administrator-only. Token scopes still apply.
func (s *AccessService) IndependentBackupPermissions(ctx context.Context, principal Principal, owner *int64) ([]model.PermissionID, error) {
	if !principal.Admin && (owner == nil || *owner != principal.UserID) {
		return nil, nil
	}

	role, err := s.store.Role(ctx, database.OwnerRole)

	return principal.restrictServer(roleActions(role)), err
}

// ServerSummaryPage pages only the inventory visible to this account and credential.
func (s *AccessService) ServerSummaryPage(ctx context.Context, principal Principal, request pagination.Request) (pagination.Page[repository.ServerSummary], error) {
	if !principal.tokenAllows(accessperm.ServerView) {
		return pagination.New[repository.ServerSummary](nil, request, 0), nil
	}

	return s.store.ServerSummaryPage(ctx, principal.UserID, principal.Admin, func(role database.Role) bool {
		return slices.Contains(principal.restrictServer(roleActions(role)), accessperm.ServerView)
	}, request)
}

// ApplyServerPermissions authorizes a listing without per-server database reads.
func (s *AccessService) ApplyServerPermissions(ctx context.Context, principal Principal, servers []model.Server) error {
	ids := make([]string, 0, len(servers))
	owner := false

	for _, server := range servers {
		if principal.Admin || server.OwnerUserID == principal.UserID {
			owner = true
		} else {
			ids = append(ids, server.ID)
		}
	}

	var ownerPermissions []model.PermissionID

	if owner {
		role, err := s.store.Role(ctx, database.OwnerRole)
		if err != nil {
			return err
		}

		ownerPermissions = roleActions(role)
	}

	members, err := s.store.MemberPermissions(ctx, principal.UserID, ids)
	if err != nil {
		return err
	}

	for i := range servers {
		owned := principal.Admin || servers[i].OwnerUserID == principal.UserID

		permissions := members[servers[i].ID]
		if owned {
			permissions = ownerPermissions
		}

		servers[i].Permissions = principal.restrictServer(permissions)
		servers[i].CanManageAccess = owned && (principal.APITokenID == 0 || slices.Contains(principal.TokenScopes, accessperm.AllAccess))
	}

	return nil
}

// CanManageServer requires actual ownership; a custom role cannot delegate access.
func (s *AccessService) CanManageServer(ctx context.Context, principal Principal, id string) (bool, error) {
	if principal.APITokenID != 0 && !slices.Contains(principal.TokenScopes, accessperm.AllAccess) {
		return false, nil
	}

	owner, err := s.store.Owner(ctx, id)

	return principal.Admin || owner != nil && owner.ID == principal.UserID, err
}

// Owner validates an enabled account for server creation or ownership transfer.
func (s *AccessService) Owner(ctx context.Context, id int64) (database.User, error) {
	user, err := s.store.User(ctx, id)
	if err == nil && user.Disabled {
		return user, repository.ErrAccessInput
	}

	return user, err
}

// ServerCreationOwner resolves the requested owner and checks destination provisioning access.
func (s *AccessService) ServerCreationOwner(ctx context.Context, principal Principal, requestedOwner int64, sparkID string) (int64, error) {
	ownerID := principal.UserID
	if requestedOwner != 0 {
		if !principal.Admin {
			return 0, repository.ErrAccessDenied
		}

		ownerID = requestedOwner
	}

	if _, err := s.Owner(ctx, ownerID); err != nil {
		return 0, err
	}

	allowed, err := s.CanProvision(ctx, principal, sparkID)
	if err != nil {
		return 0, err
	}

	if !allowed {
		return 0, repository.ErrAccessDenied
	}

	return ownerID, nil
}

// ServerAccess returns the current owner and explicit collaborator grants.
func (s *AccessService) ServerAccess(ctx context.Context, id string) (*database.User, []database.ServerAccessGrant, error) {
	owner, err := s.store.Owner(ctx, id)
	if err != nil {
		return nil, nil, err
	}

	members, err := s.store.Members(ctx, id)

	return owner, members, err
}

// TransferOwner is exposed only to platform administrators.
func (s *AccessService) TransferOwner(ctx context.Context, id string, userID int64) error {
	return s.store.TransferOwner(ctx, id, userID)
}
