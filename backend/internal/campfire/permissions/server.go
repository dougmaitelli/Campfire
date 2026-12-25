// Package permissions defines server actions and their permission dependencies.
package permissions

import (
	"slices"

	"campfire/internal/shared/model"
)

// Definition describes a grant shown by role and token editors.
type Definition struct {
	ID       ID     `json:"id"`
	Group    string `json:"group"`
	Label    string `json:"label"`
	Requires []ID   `json:"requires"`
}

var server = []Definition{
	{ServerView, "Server", "View overview, status, and metrics", []ID{}},
	{ServerConsoleRead, "Console", "Read logs and live console output", []ID{ServerView}},
	{ServerOperate, "Server", "Install, start, stop, restart, and kill; includes console reading", []ID{ServerConsoleRead}},
	{ServerConsoleWrite, "Console", "Send console commands", []ID{ServerOperate}},
	{ServerConfigure, "Server", "Edit configuration, resource reservations, and backup policy", []ID{ServerOperate}},
	{ServerReinstall, "Server", "Update or reinstall game files and update the runtime image", []ID{ServerOperate}},
	{ServerFilesRead, "Files", "Browse, read, and download files", []ID{ServerOperate}},
	{ServerFilesWrite, "Files", "Create, upload, edit, move, archive, extract, and change file permissions", []ID{ServerFilesRead}},
	{ServerFilesDelete, "Files", "Delete files and folders", []ID{ServerFilesWrite}},
	{ServerBackupsRead, "Backups", "View backup lists and metadata", []ID{ServerOperate}},
	{ServerBackupsCreate, "Backups", "Create, rename, and pin backups", []ID{ServerBackupsRead}},
	{ServerBackupsRestore, "Backups", "Restore game files from a backup", []ID{ServerBackupsRead}},
	{ServerBackupsDownload, "Backups", "Download archives containing server data", []ID{ServerBackupsRead}},
	{ServerBackupsDelete, "Backups", "Delete backups", []ID{ServerBackupsRead}},
	{ServerSchedulesRead, "Schedules", "View schedules and execution history", []ID{ServerOperate}},
	{ServerSchedulesManage, "Schedules", "Create, edit, enable, and remove schedules", []ID{ServerSchedulesRead}},
	{ServerSchedulesRun, "Schedules", "Run schedules and retry their executions", []ID{ServerSchedulesRead}},
	{ServerPluginsRun, "Plugins", "Run all current and future manual plugin actions on this server", []ID{ServerView}},
	{ServerDelete, "Server", "Delete the server and its game data", []ID{ServerOperate}},
}

// Catalog returns a private copy so consumers cannot change authorization rules.
func Catalog() []Definition {
	result := slices.Clone(server)
	for i := range result {
		result[i].Requires = slices.Clone(result[i].Requires)
	}

	return result
}

// TokenCatalog omits actions that require the user's own browser session.
func TokenCatalog() []Definition {
	return slices.DeleteFunc(Catalog(), func(item Definition) bool { return item.ID == ServerPluginsRun })
}

// All lists the grants available to server owners.
func All() []ID {
	result := make([]ID, 0, len(server))
	for _, item := range server {
		result = append(result, item.ID)
	}

	return result
}

// Valid reports whether an identifier is a supported server grant.
func Valid(action ID) bool { return slices.Contains(All(), action) }

// Expand adds prerequisite grants, preserving other validated scope names.
func Expand(actions []ID) []ID {
	result := slices.Clone(actions)
	for {
		before := len(result)
		for _, item := range server {
			if !slices.Contains(result, item.ID) {
				continue
			}

			for _, dependency := range item.Requires {
				if !slices.Contains(result, dependency) {
					result = append(result, dependency)
				}
			}
		}

		if len(result) == before {
			break
		}
	}

	slices.Sort(result)

	return slices.Compact(result)
}

// Restrict removes incomplete grants after intersecting user access and token scopes.
// It never restores a prerequisite excluded by a token.
func Restrict(actions []ID) []ID {
	result := slices.Clone(actions)
	for {
		before := len(result)
		for _, item := range server {
			if !slices.Contains(result, item.ID) {
				continue
			}

			for _, dependency := range item.Requires {
				if !slices.Contains(result, dependency) {
					result = slices.DeleteFunc(result, func(value ID) bool { return value == item.ID })
					break
				}
			}
		}

		if len(result) == before {
			return result
		}
	}
}

// FilePolicy keeps POST exposure opt-in, independent of the grant used by SFTP.
type FilePolicy struct {
	Grant           ID
	AdditionalGrant ID
	PublicPOST      bool
}

// File returns the primary grant for SFTP and operation recognition by the audit log.
func File(operation model.FileOperation) ID { return FileAccess(operation).Grant }

// FileAccess returns a zero policy for unknown and internal operations.
func FileAccess(operation model.FileOperation) FilePolicy {
	switch operation {
	case model.FileOperationList, model.FileOperationSearch, model.FileOperationDiskUsage,
		model.FileOperationChecksum, model.FileOperationArchiveBrowse, model.FileOperationStat,
		model.FileOperationRead, model.FileOperationReadChunk:
		return FilePolicy{Grant: ServerFilesRead, PublicPOST: true}
	case model.FileOperationWrite, model.FileOperationMkdir, model.FileOperationRename, model.FileOperationChmod,
		model.FileOperationUploadBegin, model.FileOperationUploadChunk, model.FileOperationUploadCommit, model.FileOperationUploadCancel,
		model.FileOperationCompress, model.FileOperationCompressStart, model.FileOperationCompressStatus, model.FileOperationCompressCancel,
		model.FileOperationExtract, model.FileOperationExtractStart, model.FileOperationExtractStatus, model.FileOperationExtractResolve, model.FileOperationExtractCancel:
		return FilePolicy{Grant: ServerFilesWrite, PublicPOST: true}
	case model.FileOperationCopy:
		return FilePolicy{Grant: ServerFilesWrite, AdditionalGrant: ServerFilesRead, PublicPOST: true}
	case model.FileOperationDelete:
		return FilePolicy{Grant: ServerFilesDelete, PublicPOST: true}
	default:
		return FilePolicy{}
	}
}

// Action maps runtime operations, including scheduled operations, to their grant.
func Action(action model.ServerAction) ID {
	switch action {
	case model.ServerActionInstall, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill:
		return ServerOperate
	case model.ServerActionUpdate, model.ServerActionUpdateRuntime, model.ServerActionReinstall:
		return ServerReinstall
	case model.ServerActionBackup:
		return ServerBackupsCreate
	case model.ServerActionRestore:
		return ServerBackupsRestore
	case model.ServerActionCommand:
		return ServerConsoleWrite
	default:
		return ""
	}
}
