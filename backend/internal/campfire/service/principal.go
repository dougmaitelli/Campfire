package service

import (
	"context"
	"slices"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

// Principal is derived from persisted credentials, never from client-supplied roles.
type Principal struct {
	recentAuthUntil   int64
	viewAs            bool
	Language          string               `json:"language,omitempty"`
	APITokenID        int64                `json:"api_token_id,omitempty"`
	TokenScopes       []model.PermissionID `json:"-"`
	ScopeLimit        []model.PermissionID `json:"-"`
	CredentialVersion int64                `json:"-"`
	UserID            int64                `json:"user_id"`
	Username          string               `json:"username"`
	Name              string               `json:"name"`
	Picture           string               `json:"picture"`
	RoleID            int64                `json:"role_id"`
	Role              string               `json:"role"`
	Admin             bool                 `json:"admin"`
	Permissions       []model.PermissionID `json:"permissions"`
}

// PrincipalFromSession uses the account and permission set freshly loaded during authentication.
func PrincipalFromSession(session database.UserSession) Principal {
	return Principal{recentAuthUntil: recentAuthDeadline(session), UserID: session.UserID, Language: session.User.Language, Username: session.User.Username, Name: session.User.Name, Picture: session.User.Picture, RoleID: session.User.RoleID, Role: session.User.Role.Name, Admin: session.User.RoleID == database.AdminRole, Permissions: roleActions(session.User.Role), CredentialVersion: session.User.CredentialVersion}
}

// Allows checks a platform action against the user's permissions and token scopes.
func (p Principal) Allows(action model.PermissionID) bool {
	return p.tokenAllows(action) && (p.Admin || slices.Contains(p.Permissions, action))
}

func (p Principal) ownSession() bool {
	return p.UserID > 0 && p.APITokenID == 0 && p.ScopeLimit == nil && !p.viewAs
}

// CanManagePlugins requires an administrator's own browser session, even for reads.
func (p Principal) CanManagePlugins() bool {
	return p.ownSession() && p.Admin && p.RoleID == database.AdminRole
}

// CanManageIntegrations centralizes the admin and unrestricted-token boundary.
func (p Principal) CanManageIntegrations() bool {
	return p.Admin && p.tokenAllows(accessperm.AllAccess)
}

func (p Principal) tokenAllows(action model.PermissionID) bool {
	if p.ScopeLimit != nil && !slices.Contains(p.ScopeLimit, accessperm.AllAccess) && !slices.Contains(p.ScopeLimit, action) {
		return false
	}

	return p.APITokenID == 0 || slices.Contains(p.TokenScopes, accessperm.AllAccess) || slices.Contains(p.TokenScopes, action)
}

func (p Principal) restrictServer(actions []model.PermissionID) []model.PermissionID {
	actions = accessperm.Expand(actions)
	if p.ownSession() {
		return actions
	}

	return accessperm.Restrict(slices.DeleteFunc(actions, func(action model.PermissionID) bool {
		return action == accessperm.ServerPluginsRun || !p.tokenAllows(action)
	}))
}

// ViewAsPrincipal resolves fresh account grants without creating credentials for that account.
func (s *AccessService) ViewAsPrincipal(ctx context.Context, actor Principal, userID int64) (Principal, error) {
	if !actor.Admin || actor.RoleID != database.AdminRole || actor.APITokenID != 0 {
		return Principal{}, repository.ErrAccessDenied
	}

	if userID <= 0 || userID == actor.UserID {
		return Principal{}, repository.ErrAccessInput
	}

	user, err := s.store.User(ctx, userID)
	if err != nil {
		return Principal{}, err
	}

	if user.Disabled {
		return Principal{}, repository.ErrAccessInput
	}

	user.Role, err = s.store.Role(ctx, user.RoleID)
	if err != nil {
		return Principal{}, err
	}

	principal := PrincipalFromSession(database.UserSession{UserID: user.ID, User: user})
	principal.viewAs = true

	return s.EffectivePrincipal(ctx, principal)
}
