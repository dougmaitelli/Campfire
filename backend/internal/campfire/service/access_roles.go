package service

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

// RoleView exposes action names without ORM association details.
type RoleView struct {
	ID          int64                `json:"id"`
	Name        string               `json:"name"`
	Scope       model.RoleScope      `json:"scope"`
	Builtin     bool                 `json:"builtin"`
	Permissions []model.PermissionID `json:"permissions"`
}

func roleActions(role database.Role) []model.PermissionID {
	actions := make([]model.PermissionID, 0, len(role.Permissions))
	for _, permission := range role.Permissions {
		actions = append(actions, permission.Permission)
	}

	slices.Sort(actions)

	return actions
}

// Roles returns the built-in and custom role catalog.
func (s *AccessService) Roles(ctx context.Context) ([]RoleView, error) {
	roles, err := s.store.Roles(ctx)

	views := make([]RoleView, 0, len(roles))
	for _, role := range roles {
		views = append(views, RoleView{role.ID, role.Name, role.Scope, role.Builtin, roleActions(role)})
	}

	return views, err
}

// SaveRole permits platform creation grants or server-scoped actions, never custom admin bypasses.
func (s *AccessService) SaveRole(ctx context.Context, id int64, name string, scope model.RoleScope, permissions []model.PermissionID) (RoleView, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) || scope != model.RoleScopePlatform && scope != model.RoleScopeServer {
		return RoleView{}, repository.ErrAccessInput
	}

	allowed := []model.PermissionID{accessperm.ServersCreate}
	if scope == model.RoleScopeServer {
		allowed = accessperm.All()
	}

	role := database.Role{ID: id, Name: name, Scope: scope}
	if scope == model.RoleScopeServer {
		for _, action := range permissions {
			if !slices.Contains(allowed, action) {
				return RoleView{}, repository.ErrAccessInput
			}
		}

		permissions = accessperm.Expand(permissions)
	}

	slices.Sort(permissions)

	for _, permission := range slices.Compact(permissions) {
		if !slices.Contains(allowed, permission) {
			return RoleView{}, repository.ErrAccessInput
		}

		role.Permissions = append(role.Permissions, database.RolePermission{Permission: permission})
	}

	if scope == model.RoleScopeServer && !slices.Contains(permissions, accessperm.ServerView) {
		return RoleView{}, repository.ErrAccessInput
	}

	if err := s.store.SaveRole(ctx, &role); err != nil {
		return RoleView{}, err
	}

	return RoleView{role.ID, role.Name, role.Scope, role.Builtin, roleActions(role)}, nil
}

// DeleteRole removes an unused custom role.
func (s *AccessService) DeleteRole(ctx context.Context, id int64) error {
	return s.store.DeleteRole(ctx, id)
}
