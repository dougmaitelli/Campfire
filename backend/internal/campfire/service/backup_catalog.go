package service

import (
	"context"
	"slices"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
)

type archiveCapabilities uint8

const (
	archiveDownload archiveCapabilities = 1 << iota
	archiveEdit
	archiveDelete
)

// Catalog lists readable archives, including disconnected placements, with the caller's allowed actions.
func (s *BackupService) Catalog(ctx context.Context, principal Principal) ([]model.CatalogBackup, error) {
	if !principal.tokenAllows(accessperm.ServerBackupsRead) {
		return []model.CatalogBackup{}, nil
	}

	permissions, err := s.Store.CatalogRolePermissions(ctx, principal.UserID, principal.Admin)
	if err != nil {
		return nil, err
	}

	filter, capabilities := catalogAccess(principal, permissions)
	if !filter.OwnerReadable && len(filter.ReadableRoles) == 0 {
		return []model.CatalogBackup{}, nil
	}

	rows, err := s.Store.ListCatalog(ctx, filter)
	if err != nil {
		return nil, err
	}

	canProvision := principal.Allows(accessperm.ServersCreate)
	items := make([]model.CatalogBackup, 0, len(rows))

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, row := range rows {
		grants := capabilities[database.OwnerRole]
		if row.DirectRoleID != 0 || row.AccountRoleID != 0 {
			grants = capabilities[row.DirectRoleID] | capabilities[row.AccountRoleID]
		}

		canDownload := grants&archiveDownload != 0
		items = append(items, model.CatalogBackup{
			Backup:   s.progressView(row.Backup, s.uploading[row.ServerID] == row.Name),
			ServerID: row.ServerID, ServerName: row.ServerName,
			LocalSparkID: row.LocalSparkID, LocalSparkName: row.LocalSparkName,
			CanDownload: canDownload, CanEdit: grants&archiveEdit != 0, CanDelete: grants&archiveDelete != 0,
			CanCreateServer: row.Portable && canDownload && canProvision,
		})
	}

	return items, nil
}

// Resolve scope prerequisites once per granted role, not once per archive or server.
func catalogAccess(principal Principal, permissions []database.RolePermission) (repository.BackupCatalogFilter, map[int64]archiveCapabilities) {
	byRole := make(map[int64][]model.PermissionID)
	for _, permission := range permissions {
		byRole[permission.RoleID] = append(byRole[permission.RoleID], permission.Permission)
	}

	filter := repository.BackupCatalogFilter{UserID: principal.UserID, Admin: principal.Admin}
	capabilities := make(map[int64]archiveCapabilities, len(byRole))

	for role, raw := range byRole {
		actions := principal.restrictServer(raw)
		if !slices.Contains(actions, accessperm.ServerBackupsRead) {
			continue
		}

		if role == database.OwnerRole {
			filter.OwnerReadable = true
		} else {
			filter.ReadableRoles = append(filter.ReadableRoles, role)
		}

		var grants archiveCapabilities
		if slices.Contains(actions, accessperm.ServerBackupsDownload) {
			grants |= archiveDownload
		}

		if slices.Contains(actions, accessperm.ServerBackupsCreate) {
			grants |= archiveEdit
		}

		if slices.Contains(actions, accessperm.ServerBackupsDelete) {
			grants |= archiveDelete
		}

		capabilities[role] = grants
	}

	return filter, capabilities
}
