package service

import (
	"context"
	"strings"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
)

// AccessGrantInput targets exactly one user or account role and specifies the access level.
type AccessGrantInput struct {
	Username     string `json:"username"`
	RoleID       *int64 `json:"role_id"`
	AccessRoleID int64  `json:"access_role_id"`
}

func (s *AccessService) grantSubject(ctx context.Context, input AccessGrantInput) (*int64, error) {
	if (strings.TrimSpace(input.Username) == "") == (input.RoleID == nil) {
		return nil, repository.ErrAccessInput
	}

	if input.RoleID != nil {
		return nil, nil
	}

	return s.grantUserID(ctx, input.Username)
}

func (s *AccessService) grantUserID(ctx context.Context, username string) (*int64, error) {
	user, err := s.auth.store.FindCredential(ctx, strings.ToLower(strings.TrimSpace(username)))
	if err != nil {
		return nil, err
	}

	if user == nil || user.Disabled {
		return nil, repository.ErrAccessInput
	}

	return &user.ID, nil
}

// Share lets owners and administrators assign a server role to a collaborator.
func (s *AccessService) Share(ctx context.Context, principal Principal, id, username string, roleID int64) error {
	allowed, err := s.CanManageServer(ctx, principal, id)
	if err != nil {
		return err
	}

	if !allowed {
		return repository.ErrAccessDenied
	}

	userID, err := s.grantUserID(ctx, username)
	if err != nil {
		return err
	}

	return s.store.SetMember(ctx, id, *userID, roleID)
}

// RemoveMember revokes a collaborator without deleting the account.
func (s *AccessService) RemoveMember(ctx context.Context, id string, userID int64) error {
	return s.store.RemoveMember(ctx, id, userID)
}

// GrantServer validates and saves a server access grant.
func (s *AccessService) GrantServer(ctx context.Context, principal Principal, id string, input AccessGrantInput) (int64, error) {
	allowed, err := s.CanManageServer(ctx, principal, id)
	if err != nil {
		return 0, err
	}

	if !allowed {
		return 0, repository.ErrAccessDenied
	}

	userID, err := s.grantSubject(ctx, input)
	if err != nil {
		return 0, err
	}

	return s.store.CreateServerGrant(ctx, database.ServerAccessGrant{
		ServerID: id, UserID: userID, RoleID: input.RoleID, AccessRoleID: input.AccessRoleID,
	})
}

// SetSparkRoles changes provisioning grants without granting Spark management.
func (s *AccessService) SetSparkRoles(ctx context.Context, id string, ids []int64) error {
	return s.store.SetSparkRoles(ctx, id, ids)
}

// GrantSpark validates and saves a Spark creation grant.
func (s *AccessService) GrantSpark(ctx context.Context, id string, input AccessGrantInput) (int64, error) {
	if input.AccessRoleID != 0 && input.AccessRoleID != database.CreatorRole {
		return 0, repository.ErrAccessInput
	}

	userID, err := s.grantSubject(ctx, input)
	if err != nil {
		return 0, err
	}

	return s.store.CreateSparkGrant(ctx, database.SparkAccessGrant{
		SparkID: id, UserID: userID, RoleID: input.RoleID, AccessRoleID: database.CreatorRole,
	})
}

// UpdateServerGrant changes the access level of one server grant.
func (s *AccessService) UpdateServerGrant(ctx context.Context, id string, grantID, level, match int64) error {
	return s.store.UpdateServerGrant(ctx, id, grantID, level, match)
}

// UpdateSparkGrant changes the access level of one provisioning grant.
func (s *AccessService) UpdateSparkGrant(ctx context.Context, id string, grantID, level, match int64) error {
	return s.store.UpdateSparkGrant(ctx, id, grantID, level, match)
}

// RemoveServerGrant removes one server access grant.
func (s *AccessService) RemoveServerGrant(ctx context.Context, id string, grantID, match int64) error {
	return s.store.RemoveServerGrant(ctx, id, grantID, match)
}

// RemoveSparkGrant revokes one Spark provisioning grant.
func (s *AccessService) RemoveSparkGrant(ctx context.Context, id string, grantID, match int64) error {
	return s.store.RemoveSparkGrant(ctx, id, grantID, match)
}
