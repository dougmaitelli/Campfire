package protocol

import (
	"errors"
	"slices"
	"strings"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

// SparkUpdateTimeout bounds panel-hosted binary download and verification.
const SparkUpdateTimeout = 5 * time.Minute

// SparkPruneTimeout bounds explicit node cleanup.
const SparkPruneTimeout = 5 * time.Minute

// CommandTimeout permits bounded archive work without enlarging other RPC budgets.
func CommandTimeout(command Command) time.Duration {
	if command.Name == PruneSpark {
		return SparkPruneTimeout
	}

	if command.Name == UpdateSpark || command.Name == ReinstallSpark {
		return SparkUpdateTimeout
	}

	if command.Name == ServerFiles && command.Files != nil && (command.Files.Operation.IsArchive() || command.Files.Operation == model.FileOperationBackupUploadCommit) {
		return 30 * time.Minute
	}

	return 30 * time.Second
}

// Capability names version individual feature payloads and behavior independently
// of the wire protocol. Incompatible feature changes require a new capability
// version; only explicitly negotiated names are supported.
const (
	CapabilitySteamCMD             = "server.install.steamcmd.v1"
	CapabilitySteamCMDWindows      = "server.install.steamcmd.windows.v1"
	CapabilityConfigure            = "server.configure.v3"
	CapabilityLifecycle            = "server.lifecycle.v1"
	CapabilityFiles                = "server.files.v1"
	CapabilityFileContentSearch    = "server.files.content-search.v1"
	CapabilityFileSearch           = "server.files.search.v1"
	CapabilityRecursivePermissions = "server.files.recursive-permissions.v1"
	CapabilityFilePermissions      = "server.files.permissions.v1"
	CapabilityFileTransfer         = "server.files.transfer.v1"
	CapabilityTypedDelete          = "server.files.typed-delete.v1"
	CapabilityDiskUsage            = "server.files.disk-usage.v1"
	CapabilityFileCopy             = "server.files.copy.v1"
	CapabilityFileChecksum         = "server.files.checksum.v1"
	CapabilityArchiveBrowse        = "server.files.archive-browse.v1"
	CapabilityFileArchive          = "server.files.archive.v1"
	CapabilityArchiveProgress      = "server.files.archive-progress.v1"
	CapabilityArchiveFormats       = "server.files.archive-formats.v1"
	CapabilityExtractConflicts     = "server.files.extract-conflicts.v1"
	CapabilityBackups              = "server.backups.v4"
	CapabilityBackupRemote         = "server.backups.remote.v1"
	CapabilityMetrics              = "server.metrics.v1"
	CapabilityConsole              = "server.console.stream.v1"
	CapabilityLogAlerts            = "server.log-alerts.v1"
	CapabilityCrashRecords         = "server.crash-records.v1"
	CapabilityDiskQuota            = "server.disk-quota.v1"
	CapabilityJobs                 = "server.jobs.v1"
	CapabilityReinstall            = "server.reinstall.v1"
	CapabilitySelfUpdate           = "spark.self-update.v1"
	CapabilitySelfReinstall        = "spark.self-reinstall.v1"
	CapabilityDiagnostics          = "spark.diagnostics.v1"
	CapabilityPrune                = "spark.prune.v1"
	CapabilityRestartPolicy        = "server.restart-policy.v1"
	CapabilityGameIntegration      = "server.game-integration.v1"
	CapabilityGameEvents           = "server.game-events.v1"
	CapabilityGameMedia            = "server.game-media.v1"
	CapabilityGameRegistration     = "server.game-registration.v1"
	CapabilityGameStateLists       = "server.game-state-lists.v1"
)

// SupportedCapabilities returns a fresh catalog of features implemented here.
func SupportedCapabilities() []string {
	return []string{CapabilityConfigure, CapabilitySteamCMD, CapabilitySteamCMDWindows, CapabilityLifecycle, CapabilityRestartPolicy, CapabilityFiles, CapabilityFileTransfer, CapabilityTypedDelete, CapabilityDiskUsage, CapabilityFileCopy, CapabilityFileChecksum, CapabilityArchiveBrowse, CapabilityFileArchive, CapabilityArchiveProgress, CapabilityArchiveFormats, CapabilityExtractConflicts, CapabilityFileSearch, CapabilityFileContentSearch, CapabilityFilePermissions, CapabilityRecursivePermissions, CapabilityBackups, CapabilityBackupRemote, CapabilityMetrics, CapabilityConsole, CapabilityLogAlerts, CapabilityCrashRecords, CapabilityDiskQuota, CapabilityJobs, CapabilityReinstall, CapabilitySelfUpdate, CapabilitySelfReinstall, CapabilityDiagnostics, CapabilityPrune, CapabilityGameIntegration, CapabilityGameEvents, CapabilityGameMedia, CapabilityGameRegistration, CapabilityGameStateLists}
}

// ValidCapabilities bounds handshake input while allowing unknown future names.
func ValidCapabilities(items []string) bool {
	if len(items) > 64 {
		return false
	}

	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if len(item) > 64 || seen[item] || !utils.IsValidIdentifier(item) {
			return false
		}

		seen[item] = true
	}

	return true
}

// Negotiate selects the highest mutually supported wire version and only known,
// explicitly advertised capabilities. Missing capabilities never imply support.
func Negotiate(hello Message) (int, []string, error) {
	minimum := hello.MinimumProtocol
	if minimum == 0 {
		minimum = hello.Protocol
	}

	if minimum < 1 || hello.Protocol < minimum || hello.Protocol < MinimumProtocolVersion || minimum > ProtocolVersion || !ValidCapabilities(hello.Capabilities) {
		return 0, nil, errors.New("no compatible Spark protocol or invalid capability advertisement")
	}

	selected := make([]string, 0)

	for _, capability := range SupportedCapabilities() {
		if slices.Contains(hello.Capabilities, capability) {
			selected = append(selected, capability)
		}
	}

	slices.Sort(selected)

	return min(hello.Protocol, ProtocolVersion), selected, nil
}

// ValidateWelcome rejects unoffered versions or capabilities from the panel.
func ValidateWelcome(welcome Message, offered []string) error {
	if welcome.Type != MessageTypeWelcome || welcome.Protocol < MinimumProtocolVersion || welcome.Protocol > ProtocolVersion || !ValidCapabilities(welcome.Capabilities) {
		return errors.New("invalid panel capability negotiation")
	}

	for _, capability := range welcome.Capabilities {
		if !slices.Contains(offered, capability) {
			return errors.New("panel selected an unoffered capability")
		}
	}

	return nil
}

// Require returns an explicit feature error rather than sending unsupported work.
func Require(negotiated []string, required ...string) error {
	for _, capability := range required {
		if !slices.Contains(negotiated, capability) {
			return &CommandError{Code: ErrorUnsupportedCapability, Message: "Spark does not support required capability " + capability + ". Update the Spark or use a compatible node."}
		}
	}

	return nil
}

var commandCapabilities = map[CommandName][]string{
	DiagnoseSpark:   {CapabilityDiagnostics},
	PruneSpark:      {CapabilityPrune},
	UpdateSpark:     {CapabilitySelfUpdate},
	ReinstallSpark:  {CapabilitySelfReinstall},
	ConfigureServer: {CapabilityConfigure},
	ServerJob:       {CapabilityJobs},
	ServerFiles:     {CapabilityFiles},
	ServerAction:    {CapabilityLifecycle},
}

var fileOperationCapabilities = map[model.FileOperation]string{
	model.FileOperationCompressStart:  CapabilityArchiveProgress,
	model.FileOperationCompressStatus: CapabilityArchiveProgress,
	model.FileOperationCompressCancel: CapabilityArchiveProgress,
	model.FileOperationDiskUsage:      CapabilityDiskUsage,
	model.FileOperationCopy:           CapabilityFileCopy,
	model.FileOperationChecksum:       CapabilityFileChecksum,
	model.FileOperationArchiveBrowse:  CapabilityArchiveBrowse,
	model.FileOperationSearch:         CapabilityFileSearch,
	model.FileOperationChmod:          CapabilityFilePermissions,
	model.FileOperationStat:           CapabilityFileTransfer,
	model.FileOperationReadChunk:      CapabilityFileTransfer,
	model.FileOperationUploadBegin:    CapabilityFileTransfer,
	model.FileOperationUploadChunk:    CapabilityFileTransfer,
	model.FileOperationUploadCommit:   CapabilityFileTransfer,
	model.FileOperationUploadCancel:   CapabilityFileTransfer,
	model.FileOperationCompress:       CapabilityFileArchive,
	model.FileOperationExtract:        CapabilityFileArchive,
	model.FileOperationExtractStart:   CapabilityExtractConflicts,
	model.FileOperationExtractStatus:  CapabilityExtractConflicts,
	model.FileOperationExtractResolve: CapabilityExtractConflicts,
	model.FileOperationExtractCancel:  CapabilityExtractConflicts,
}

var runtimeActionCapabilities = map[model.ServerAction][]string{
	model.ServerActionMetrics:   {CapabilityMetrics},
	model.ServerActionBackup:    {CapabilityLifecycle, CapabilityBackups},
	model.ServerActionRestore:   {CapabilityLifecycle, CapabilityBackups},
	model.ServerActionUpdate:    {CapabilityLifecycle, CapabilityReinstall},
	model.ServerActionReinstall: {CapabilityLifecycle, CapabilityReinstall},
}

func requiresArchiveFormats(files model.FileRequest) bool {
	switch files.Operation {
	case model.FileOperationExtract, model.FileOperationExtractStart:
		format := model.ArchiveFormatForName(files.Path)
		return format.IsTar() && format != model.ArchiveTarGzip
	case model.FileOperationCompress, model.FileOperationCompressStart:
		format := model.ArchiveFormatForName(files.Destination)
		return format == model.ArchiveZIP || (format == model.ArchiveTarGzip && !strings.HasSuffix(files.Destination, ".tar.gz"))
	default:
		return false
	}
}

// InstallerCapabilities keeps Linux SteamCMD compatible with existing Sparks.
func InstallerCapabilities(i *model.Installer) []string {
	if !i.IsSteamCMD() {
		return nil
	}

	if i.Platform == "windows" {
		return []string{CapabilitySteamCMD, CapabilitySteamCMDWindows}
	}

	return []string{CapabilitySteamCMD}
}

// RequiredCapabilities covers every command extension at both dispatch boundaries.
func RequiredCapabilities(command Command) []string {
	required := slices.Clone(commandCapabilities[command.Name])
	if command.Name == ConfigureServer && command.Deployment != nil {
		required = append(required, InstallerCapabilities(command.Deployment.Ember.Installer)...)
	}

	if command.Name == ConfigureServer && command.Deployment != nil && len(command.Deployment.Ember.LogAlerts) > 0 {
		required = append(required, CapabilityLogAlerts)
	}

	if command.Name == ConfigureServer && command.Deployment != nil && command.Deployment.Configuration.RestartPolicy.Effective() != model.RestartUnlessStopped {
		required = append(required, CapabilityRestartPolicy)
	}

	if command.Name == ConfigureServer && command.Deployment != nil && command.Deployment.Configuration.GameIntegration {
		required = append(required, CapabilityGameIntegration)
	}

	if command.Name == ServerFiles && command.Files != nil {
		if command.Files.Operation == model.FileOperationDelete && command.Files.ExpectedKind != "" {
			required = append(required, CapabilityTypedDelete)
		}

		if command.Files.Operation == model.FileOperationChmod && command.Files.Recursive {
			required = append(required, CapabilityRecursivePermissions)
		}

		if command.Files.Operation == model.FileOperationSearch && command.Files.SearchContents {
			required = append(required, CapabilityFileContentSearch)
		}

		if requiresArchiveFormats(*command.Files) {
			required = append(required, CapabilityArchiveFormats)
		}

		if command.Files.Operation.IsExtraction() && command.Files.Extraction != nil && command.Files.Extraction.Fresh {
			required = append(required, CapabilityArchiveProgress)
		}

		if command.Files.Operation.IsBackup() {
			return []string{CapabilityBackups}
		}

		if capability, ok := fileOperationCapabilities[command.Files.Operation]; ok {
			required = append(required, capability)
		}
	}

	if command.Name == ServerAction && command.Runtime != nil {
		if capabilities, ok := runtimeActionCapabilities[command.Runtime.Action]; ok {
			required = slices.Clone(capabilities)
		}

		if command.Runtime.Action == model.ServerActionRestore && command.Runtime.BackupSource != nil {
			required = append(required, CapabilityBackupRemote)
		}
	}

	return required
}
