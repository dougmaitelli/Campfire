package service

import (
	"context"
	"slices"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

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
