package model

import "campfire/internal/shared/workprogress"

// RuntimeState describes the server state exposed by Spark and the panel.
type RuntimeState string

// Runtime states are separate from Docker's container inspection states.
const (
	RuntimeStateNotInstalled RuntimeState = "not_installed"
	RuntimeStateInstalling   RuntimeState = "installing"
	RuntimeStateUpdating     RuntimeState = "updating"
	RuntimeStateReinstalling RuntimeState = "reinstalling"
	RuntimeStateStarting     RuntimeState = "starting"
	RuntimeStateRunning      RuntimeState = "running"
	RuntimeStateStopping     RuntimeState = "stopping"
	RuntimeStateStopped      RuntimeState = "stopped"
	RuntimeStateRestarting   RuntimeState = "restarting"
	RuntimeStateDeleting     RuntimeState = "deleting"
	RuntimeStateDeleted      RuntimeState = "deleted"
	RuntimeStateUnknown      RuntimeState = "unknown"
	RuntimeStateOffline      RuntimeState = "offline"
	RuntimeStateCreated      RuntimeState = "created"
	RuntimeStatePaused       RuntimeState = "paused"
	RuntimeStateExited       RuntimeState = "exited"
	RuntimeStateDead         RuntimeState = "dead"
	RuntimeStateRemoving     RuntimeState = "removing"
	RuntimeStateMissing      RuntimeState = "missing"
)

// ServerAction identifies a lifecycle operation or runtime inspection.
type ServerAction string

// Server actions keep their JSON values across panel and Spark transports.
const (
	ServerActionInstall       ServerAction = "install"
	ServerActionUpdate        ServerAction = "update"
	ServerActionUpdateRuntime ServerAction = "update_runtime"
	ServerActionReinstall     ServerAction = "reinstall"
	ServerActionStart         ServerAction = "start"
	ServerActionStop          ServerAction = "stop"
	ServerActionRestart       ServerAction = "restart"
	ServerActionKill          ServerAction = "kill"
	ServerActionDelete        ServerAction = "delete"
	ServerActionStatus        ServerAction = "status"
	ServerActionLogs          ServerAction = "logs"
	ServerActionCommand       ServerAction = "command"
	ServerActionMetrics       ServerAction = "metrics"
	ServerActionBackup        ServerAction = "backup"
	ServerActionRestore       ServerAction = "restore"
	ServerActionTransfer      ServerAction = "transfer"
)

// IsInstallerAction identifies game installation and maintenance, not a runtime
// image update or a restore that may launch an installer as one of its steps.
func (a ServerAction) IsInstallerAction() bool {
	return a == ServerActionInstall || a == ServerActionUpdate || a == ServerActionReinstall
}

// LocksFileSystem reports whether an asynchronous action needs exclusive game-data access.
// Unrecognized actions remain locked until explicitly classified as safe.
func (a ServerAction) LocksFileSystem() bool {
	switch a {
	case ServerActionStart, ServerActionStop, ServerActionRestart, ServerActionKill:
		return false
	default:
		return true
	}
}

// OperationState identifies the lifecycle state of an asynchronous operation.
type OperationState string

// Operation lifecycle states are independent of their display messages.
const (
	OperationQueued      OperationState = "queued"
	OperationRunning     OperationState = "running"
	OperationSucceeded   OperationState = "succeeded"
	OperationFailed      OperationState = "failed"
	OperationInterrupted OperationState = "interrupted"
)

// RuntimeUpdateResult reports the outcome of a runtime image replacement attempt.
type RuntimeUpdateResult string

// Runtime update results distinguish an unchanged image from replacement and rollback outcomes.
const (
	RuntimeUpdateUnchanged      RuntimeUpdateResult = "unchanged"
	RuntimeUpdateUpdated        RuntimeUpdateResult = "updated"
	RuntimeUpdateRolledBack     RuntimeUpdateResult = "rolled_back"
	RuntimeUpdateRollbackFailed RuntimeUpdateResult = "rollback_failed"
)

// RuntimeErrorCode identifies a runtime failure independently of its message.
type RuntimeErrorCode string

// Runtime failure codes are shared by Spark and the panel.
const (
	RuntimeOperationFailed      RuntimeErrorCode = "operation_failed"
	RuntimeOperationInterrupted RuntimeErrorCode = "operation_interrupted"
	RuntimeDockerFailed         RuntimeErrorCode = "docker_operation_failed"
	RuntimeInstallerFailed      RuntimeErrorCode = "installer_failed"
	RuntimeQuotaUnavailable     RuntimeErrorCode = "disk_quota_unavailable"
)

// RuntimeRequest identifies a server lifecycle operation; status is read-only.
type RuntimeRequest struct {
	BackupOptions BackupOptions `json:"backup_options,omitempty"`
	ServerID      string        `json:"server_id"`
	Action        ServerAction  `json:"action"`
	OperationID   string        `json:"operation_id,omitempty"`
	ArchiveID     string        `json:"archive_id,omitempty"`
	Content       string        `json:"content,omitempty"`
	BackupSource  *BackupSource `json:"backup_source,omitempty"`
}

// RunningResources describes the active container, not a capacity reservation.
type RunningResources struct {
	CPULimit float64      `json:"cpu_limit"`
	MemoryMB int64        `json:"memory_mb"`
	Ports    []ServerPort `json:"ports"`
	DiskMB   *int64       `json:"disk_mb,omitempty"` // only when the current disk limit is known
}

// RunningResources reports the runtime CPU and memory limits and port bindings.
func (c RuntimeConfiguration) RunningResources() *RunningResources {
	return &RunningResources{CPULimit: c.CPULimit, MemoryMB: c.MemoryMB, Ports: append([]ServerPort{}, c.Ports...)}
}

// RuntimeEvidence is Spark-to-panel data, consumed before exposing status to clients.
type RuntimeEvidence struct {
	LogObservation *LogObservation `json:"log_observation,omitempty"`
	Crashes        []CrashRecord   `json:"crashes,omitempty"`
}

// ForPanel removes all transport-only evidence, including future fields in RuntimeEvidence.
func (s RuntimeStatus) ForPanel() RuntimeStatus { s.RuntimeEvidence = RuntimeEvidence{}; return s }

// RunningAndReady distinguishes a ready game from a running container.
func (s *RuntimeStatus) RunningAndReady() bool {
	return s.State == RuntimeStateRunning && s.Ready
}

// StoppedOrReady excludes running containers still waiting for game readiness.
func (s *RuntimeStatus) StoppedOrReady() bool {
	return s.State == RuntimeStateStopped || s.RunningAndReady()
}

// CanInterruptInstaller reports whether action cancels the current execution
// instead of starting a new one.
func (s *RuntimeStatus) CanInterruptInstaller(action ServerAction) bool {
	return s.Busy && s.Operation.IsInstallerAction() && (action == ServerActionStop || action == ServerActionKill)
}

// FailedMaintenance distinguishes a retry from a first install when the
// installer has already cleared the installed flag.
func (s *RuntimeStatus) FailedMaintenance() bool {
	return (s.Operation == ServerActionUpdate || s.Operation == ServerActionReinstall) &&
		(s.OperationState == OperationFailed || s.OperationState == OperationInterrupted)
}

// RuntimeStatus reports observed state and the latest asynchronous operation.
type RuntimeStatus struct {
	RuntimeEvidence
	RunningResources       *RunningResources      `json:"running_resources,omitempty"`
	ContainerAbsent        bool                   `json:"container_absent,omitempty"` // inspected, not inferred from a missing deployment
	ActiveRevision         string                 `json:"active_revision,omitempty"`  // observed running container, not staged configuration
	VerifiedDiskMB         *int64                 `json:"verified_disk_mb,omitempty"` // verified quota, or allocation checked on a successful accounting-only start
	UpdateIncomplete       bool                   `json:"update_incomplete,omitempty"`
	GameUpdateAvailable    bool                   `json:"game_update_available,omitempty"`
	RuntimeUpdateAvailable bool                   `json:"runtime_update_available,omitempty"`
	RuntimeRecoveryPending bool                   `json:"runtime_recovery_pending,omitempty"`
	CanUpdateRuntime       bool                   `json:"can_update_runtime,omitempty"`
	RuntimeUpdateResult    RuntimeUpdateResult    `json:"runtime_update_result,omitempty"`
	SteamCMD               bool                   `json:"steamcmd,omitempty"`
	ServerID               string                 `json:"server_id"`
	State                  RuntimeState           `json:"state"`
	Ready                  bool                   `json:"ready"`
	OperationID            string                 `json:"operation_id,omitempty"`
	Operation              ServerAction           `json:"operation,omitempty"`
	OperationState         OperationState         `json:"operation_state,omitempty"`
	Progress               string                 `json:"progress,omitempty"`
	WorkProgress           *workprogress.Snapshot `json:"work_progress,omitempty"`
	Error                  string                 `json:"error,omitempty"`
	ErrorCode              RuntimeErrorCode       `json:"error_code,omitempty"`
	Busy                   bool                   `json:"busy"`
	FileSystemBusy         bool                   `json:"file_system_busy"`
	RestartRequired        bool                   `json:"restart_required"`
	DiskQuotaEnforced      bool                   `json:"disk_quota_enforced"`
	DiskQuotaError         string                 `json:"disk_quota_error,omitempty"`
	DiskQuotaErrorCode     RuntimeErrorCode       `json:"disk_quota_error_code,omitempty"`
	Logs                   string                 `json:"logs,omitempty"`
	Metrics                *ResourceUsage         `json:"metrics,omitempty"`
	LogMonitorError        string                 `json:"log_monitor_error,omitempty"`
	CrashMonitorError      string                 `json:"crash_monitor_error,omitempty"`
}
