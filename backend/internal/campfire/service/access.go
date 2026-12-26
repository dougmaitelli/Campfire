package service

import (
	"context"
	"net/mail"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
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

// RoleView exposes action names without ORM association details.
type RoleView struct {
	ID          int64                `json:"id"`
	Name        string               `json:"name"`
	Scope       model.RoleScope      `json:"scope"`
	Builtin     bool                 `json:"builtin"`
	Permissions []model.PermissionID `json:"permissions"`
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

func roleActions(role database.Role) []model.PermissionID {
	actions := make([]model.PermissionID, 0, len(role.Permissions))
	for _, permission := range role.Permissions {
		actions = append(actions, permission.Permission)
	}

	slices.Sort(actions)

	return actions
}

// AccessService owns role validation and resource-scoped permission decisions.
type AccessService struct {
	store *repository.AccessRepository
	auth  *AuthService
}

// Access returns authorization and account management for this authentication store.
func (s *AuthService) Access() *AccessService {
	store := s.store.Access().WithOIDCPolicy(s.NativeLoginEnabled(), s.disableLocal, s.autoLinkEmail)

	return &AccessService{store: store, auth: s}
}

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

// ScheduleReadScope retains the effective grants behind the history filter.
type ScheduleReadScope struct {
	repository.ScheduleAccess
	adminGrants  []model.PermissionID
	serverGrants map[string][]model.PermissionID
}

// ScheduleAccess resolves schedule and history visibility before filtering or paging.
func (s *AccessService) ScheduleAccess(ctx context.Context, principal Principal, serverID string) (ScheduleReadScope, error) {
	var scope ScheduleReadScope

	scope.IncludePlugins = principal.CanManagePlugins()

	if !principal.tokenAllows(accessperm.ServerSchedulesRead) {
		return scope, nil
	}

	if principal.Admin {
		// Unrestricted administrators can also read history for deleted servers.
		role, err := s.store.Role(ctx, database.OwnerRole)
		if err != nil {
			return scope, err
		}

		scope.adminGrants = principal.restrictServer(roleActions(role))
		scope.AllServers = slices.Contains(scope.adminGrants, accessperm.ServerSchedulesRead)

		return scope, nil
	}

	servers, err := s.store.VisibleServerOwners(ctx, principal.UserID, serverID)
	if err != nil {
		return scope, err
	}

	if err := s.ApplyServerPermissions(ctx, principal, servers); err != nil {
		return scope, err
	}

	scope.serverGrants = make(map[string][]model.PermissionID, len(servers))

	for _, server := range servers {
		if slices.Contains(server.Permissions, accessperm.ServerSchedulesRead) {
			scope.ServerIDs = append(scope.ServerIDs, server.ID)
			scope.serverGrants[server.ID] = server.Permissions
		}
	}

	return scope, nil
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

// Roles returns the built-in and custom role catalog.
func (s *AccessService) Roles(ctx context.Context) ([]RoleView, error) {
	roles, err := s.store.Roles(ctx)

	views := make([]RoleView, 0, len(roles))
	for _, role := range roles {
		views = append(views, RoleView{role.ID, role.Name, role.Scope, role.Builtin, roleActions(role)})
	}

	return views, err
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

// Users lists accounts for administrators.
func (s *AccessService) Users(ctx context.Context) ([]database.User, error) {
	return s.store.Users(ctx)
}

// Authentication middleware binds the actor to every API mutation. Internal
// provisioning and API tokens have no browser sign-in deadline.
func (s *AccessService) requireRecentActor(ctx context.Context) error {
	actor, _ := ctx.Value(actorKey{}).(Principal)
	return s.auth.requireRecentAuth(actor.recentAuthUntil)
}

// CreateUser validates and provisions a local or OIDC account.
func (s *AccessService) CreateUser(ctx context.Context, input CreateUserInput) (database.User, error) {
	if err := s.requireRecentActor(ctx); err != nil {
		return database.User{}, err
	}

	input.Name = strings.TrimSpace(input.Name)

	input.Email = utils.NormalizeEmail(input.Email)
	if !validEmail(input.Email) {
		return database.User{}, repository.ErrEmailRequired
	}

	if !validDisplayName(input.Name) {
		return database.User{}, repository.ErrAccessInput
	}

	input.Username = strings.ToLower(strings.TrimSpace(input.Username))

	var encoded string

	if input.Password == "" && s.auth.autoLinkEmail {
		if !utils.IsValidUsername(input.Username) {
			return database.User{}, ErrAuthInput
		}
	} else {
		if !validAccountInput(input.Username, input.Password) {
			return database.User{}, ErrAuthInput
		}

		release, err := s.auth.passwordWork(ctx)
		if err != nil {
			return database.User{}, err
		}
		defer release()

		encoded, err = passwordHash(input.Password)
		if err != nil {
			return database.User{}, err
		}
	}

	user := database.User{Username: input.Username, Name: input.Name, Email: input.Email, OIDCLinkEmail: &input.Email, PasswordHash: encoded, CredentialVersion: 1, RoleID: input.RoleID, Disabled: input.Disabled}
	if err := s.store.CreateUser(ctx, &user); err != nil {
		return database.User{}, err
	}

	return s.store.User(ctx, user.ID)
}

// CreateUserInput contains the account details supplied by an administrator.
type CreateUserInput struct {
	Username, Password string
	RoleID             int64
	Disabled           bool
	Name, Email        string
}

// UpdateUser changes account privileges and revokes that user's sessions.
func (s *AccessService) UpdateUser(ctx context.Context, id int64, roleID *int64, disabled *bool, password string, name, email *string) (database.User, error) {
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if !validDisplayName(trimmed) {
			return database.User{}, repository.ErrAccessInput
		}

		name = &trimmed
	}

	if email != nil {
		trimmed := utils.NormalizeEmail(*email)
		if !validEmail(trimmed) {
			return database.User{}, repository.ErrEmailRequired
		}

		email = &trimmed
	}

	recentErr := s.requireRecentActor(ctx)
	update := repository.UserUpdate{RoleID: roleID, Disabled: disabled, Name: name, Email: email, StaleSession: recentErr != nil}

	if password != "" {
		if recentErr != nil {
			return database.User{}, recentErr
		}

		if !validAccountInput("admin", password) {
			return database.User{}, ErrAuthInput
		}

		release, err := s.auth.passwordWork(ctx)
		if err != nil {
			return database.User{}, err
		}
		defer release()

		update.PasswordHash, err = passwordHash(password)
		if err != nil {
			return database.User{}, err
		}
	}

	if err := s.store.UpdateUser(ctx, id, update); err != nil {
		return database.User{}, err
	}

	return s.store.User(ctx, id)
}

func validDisplayName(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) <= limits.DisplayNameMax && !strings.ContainsFunc(name, unicode.IsControl)
}

func validEmail(email string) bool {
	if len(email) > limits.EmailMax || !utf8.ValidString(email) || strings.ContainsFunc(email, unicode.IsControl) {
		return false
	}

	address, err := mail.ParseAddress(email)

	return err == nil && address.Address == email && address.Name == ""
}

// DeleteUser cannot remove accounts that still own servers or the last active administrator.
func (s *AccessService) DeleteUser(ctx context.Context, id int64) error {
	return s.store.DeleteUser(ctx, id)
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

// Share lets owners and administrators assign a server role to a collaborator.
func (s *AccessService) Share(ctx context.Context, principal Principal, id, username string, roleID int64) error {
	allowed, err := s.CanManageServer(ctx, principal, id)
	if err != nil {
		return err
	}

	if !allowed {
		return repository.ErrAccessDenied
	}

	user, err := s.auth.store.FindCredential(ctx, strings.ToLower(strings.TrimSpace(username)))
	if err != nil {
		return err
	}

	if user == nil || user.Disabled {
		return repository.ErrAccessInput
	}

	return s.store.SetMember(ctx, id, user.ID, roleID)
}

// RemoveMember revokes a collaborator without deleting the account.
func (s *AccessService) RemoveMember(ctx context.Context, id string, userID int64) error {
	return s.store.RemoveMember(ctx, id, userID)
}

// TransferOwner is exposed only to platform administrators.
func (s *AccessService) TransferOwner(ctx context.Context, id string, userID int64) error {
	return s.store.TransferOwner(ctx, id, userID)
}

// SparkRoles lists provisioning grants for administrators.
func (s *AccessService) SparkRoles(ctx context.Context, id string) ([]int64, error) {
	return s.store.SparkRoles(ctx, id)
}

// SetSparkRoles changes provisioning grants without granting Spark management.
func (s *AccessService) SetSparkRoles(ctx context.Context, id string, ids []int64) error {
	return s.store.SetSparkRoles(ctx, id, ids)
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

	user, err := s.auth.store.FindCredential(ctx, strings.ToLower(strings.TrimSpace(input.Username)))
	if err != nil {
		return nil, err
	}

	if user == nil || user.Disabled {
		return nil, repository.ErrAccessInput
	}

	return &user.ID, nil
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

// SparkGrants lists explicit Spark provisioning grants.
func (s *AccessService) SparkGrants(ctx context.Context, id string) ([]database.SparkAccessGrant, error) {
	return s.store.SparkGrants(ctx, id)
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
