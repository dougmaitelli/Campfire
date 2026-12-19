package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
	"campfire/internal/spark/runtime/fileops"
	"campfire/internal/spark/runtime/fileops/diskusage"
)

// Manager shares lifecycle behavior between the panel and remote Spark processes.
type Manager struct {
	steam            steamMonitor
	images           updateMonitor[string, RegistryImage]
	folderSizes      diskusage.Cache
	measurementSlots chan struct{}
	Directory        string
	fileOperations   *fileops.Manager
	// GameIntegrationMount creates an isolated directory mounted into game containers.
	GameIntegrationMount func(string) (string, error)
	Docker               Executor // CLI transport on a standalone Spark; absent on injected hosts.
	containerHost        ContainerHost
	namespace            *dockerNamespace
	probeNamespace       func(context.Context) error
	chown                func(*os.File, int, int) error
	backupTransport      http.RoundTripper
	restoreDecoder       func(io.Reader, int64) (RestoreMember, error)
	Ownership            func(string, string) error
	FileOwner            func(*os.File, string) error
	Quota                DiskQuota
	quotaUnavailable     string
	pendingQuotaProbe    atomic.Bool
	retireProjects       *projectQuotas
	ctx                  context.Context
	cancel               context.CancelFunc
	mu                   sync.Mutex
	entries              map[string]*entry
	imageLocks           map[string]chan struct{}
	unresolvedImages     map[string]string // server -> original reference until migration is durable
	wg                   sync.WaitGroup
	closed               bool
	maintenance          sync.RWMutex
	metricsMu            sync.Mutex
	metrics              map[string]*metricsEntry
	transferTasks        map[string]context.CancelFunc
	logMu                sync.Mutex
	logMonitors          map[string]*logMonitor
	crashMu              sync.Mutex
	crashes              *crashMonitor
}

type entry struct {
	measurement             *folderWalk // protected by mu
	searching               bool        // protected by mu; the filesystem walk itself does not hold mu
	hostConsole             *hostConsoleLog
	platformImage           RegistryImage // local metadata for the selected immutable ID
	mu                      sync.Mutex
	recovered               atomic.Bool
	cancel                  context.CancelFunc
	interrupted             bool
	files                   *fileops.State
	uploadQuotaMB           *int64
	backupUploads           map[string]*backupUpload
	UpdateIncomplete        bool                    `json:"update_incomplete,omitempty"`
	InstallerCleanupPending bool                    `json:"installer_cleanup_pending,omitempty"`
	Installed               bool                    `json:"installed"`
	Images                  []string                `json:"images,omitempty"`
	RuntimeImageRef         string                  `json:"runtime_image_ref,omitempty"`
	RuntimeImageID          string                  `json:"runtime_image_id,omitempty"`
	PendingRuntimeUpdate    *runtimeUpdate          `json:"pending_runtime_update,omitempty"`
	LastVerifiedQuotaMB     *int64                  `json:"last_verified_quota_mb,omitempty"` // candidate for Verify, never evidence on its own
	AccountedDiskMB         *int64                  `json:"accounted_disk_mb,omitempty"`      // successful start with the usage check and no kernel quota
	RunningResources        *model.RunningResources `json:"running_resources,omitempty"`
	Revision                string                  `json:"revision"`
	Status                  model.RuntimeStatus     `json:"status"`
}

// Host supplies external services for a manager with an already configured
// container host. Containers is required. With no quota service, Spark checks disk
// usage in software. A nil Chown keeps files owned by the current process; a
// nil BackupTransport disables downloads rather than using the default network.
type Host struct {
	Containers      ContainerHost
	Quota           DiskQuota
	Chown           func(*os.File, int, int) error
	BackupTransport http.RoundTripper
	// RestoreDecoder optionally selects a member decoder for a recognized archive.
	// The reader spans the original immutable bytes and respects cancellation.
	RestoreDecoder func(io.Reader, int64) (RestoreMember, error)
}

// New constructs a manager whose background operations follow the process lifetime.
func New(ctx context.Context, directory string) *Manager {
	return newManager(ctx, directory, Host{Chown: (*os.File).Chown, BackupTransport: http.DefaultTransport}, true)
}

// NewWithHost starts the same runtime workers as New, without probing for
// host quotas or a Docker namespace. Scratch files stay under directory.
func NewWithHost(ctx context.Context, directory string, host Host) *Manager {
	if directory == "" || host.Containers == nil {
		panic("runtime.NewWithHost requires a directory and container host")
	}

	return newManager(ctx, directory, host, false)
}

func newManager(ctx context.Context, directory string, host Host, local bool) *Manager {
	ctx, cancel := context.WithCancel(ctx)

	removeAbandonedBackupUploads(directory)

	m := &Manager{measurementSlots: make(chan struct{}, 2), Directory: directory, containerHost: host.Containers, chown: host.Chown, Quota: host.Quota, backupTransport: host.BackupTransport, restoreDecoder: host.RestoreDecoder, ctx: ctx, cancel: cancel, entries: make(map[string]*entry)}

	scratch := directory

	if local {
		m.Docker = Docker{}
		m.setInitialQuota(detectDiskQuota(ctx, directory))
		m.probeNamespace = m.inspectDockerNamespace
		scratch = "" // standalone Sparks use the system temporary directory
	}

	m.Ownership = m.ownership
	m.FileOwner = m.assignFileOwner
	m.fileOperations = m.newFileOperations(scratch)
	m.wg.Go(m.watchIdleUploads)
	m.wg.Go(m.watchUpdates)

	return m
}

// Close prevents new operations and waits for in-flight work after process cancellation.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()

	if observer := m.crashObserver(); observer != nil {
		<-observer.done
	}

	m.fileOperations.Close()
	m.logMu.Lock()
	for _, monitor := range m.logMonitors {
		<-monitor.done
	}
	m.logMu.Unlock()
	m.wg.Wait()
	m.mu.Lock()

	entries := make([]*entry, 0, len(m.entries))
	for _, e := range m.entries {
		entries = append(entries, e)
	}
	m.mu.Unlock()

	for _, e := range entries {
		e.mu.Lock()
		e.closeUploads()
		e.mu.Unlock()
	}
}

// closeGameUploads releases buffers tied to the old volume, not backup uploads.
// The caller holds the server entry lock.
func (e *entry) closeGameUploads() {
	e.files.Close()
	e.files = nil
	e.uploadQuotaMB = nil
}

// closeUploads releases unpublished buffers with the server entry locked.
func (e *entry) closeUploads() {
	e.closeGameUploads()

	for id, upload := range e.backupUploads {
		upload.buffer.Close()
		delete(e.backupUploads, id)
	}
}

func (m *Manager) root(id string) string { return filepath.Join(m.Directory, id) }
func container(id string) string         { return "campfire-" + id }

// Observers can attach to saved state before storage recovery. Recovery is
// retried on requests for that server and holds only its own locks.
func (m *Manager) loadState(id string) (*entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil, errors.New("runtime is shutting down")
	}

	if e := m.entries[id]; e != nil {
		return e, nil
	}

	e := &entry{Status: model.RuntimeStatus{ServerID: id, State: model.RuntimeStateNotInstalled}}

	data, err := os.ReadFile(filepath.Join(m.root(id), "state.json"))
	if err == nil {
		if err := json.Unmarshal(data, e); err != nil {
			return nil, err
		}

		if e.LastVerifiedQuotaMB == nil {
			e.LastVerifiedQuotaMB = e.Status.VerifiedDiskMB
		}

		if e.Status.Busy {
			switch e.Status.Operation {
			case model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionReinstall, model.ServerActionRestore:
				// Older states did not mark the installer spawned by a save-data restore.
				e.InstallerCleanupPending = true
			}

			e.Status.Busy = false
			e.Status.Error = "operation interrupted by Spark restart"
			e.Status.ErrorCode = model.RuntimeOperationInterrupted
			e.Status.OperationState = model.OperationInterrupted
			e.Status.Progress = "Interrupted"
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	m.entries[id] = e
	e.Status.Busy, e.Status.FileSystemBusy = e.InstallerCleanupPending, e.InstallerCleanupPending
	e.Status.DiskQuotaEnforced = false

	return e, nil
}

var errRestoreRecovery = errors.New("server restore cleanup pending")

func (m *Manager) load(id string) (*entry, error) {
	e, err := m.loadState(id)
	if err != nil {
		return nil, err
	}

	if e.recovered.Load() {
		return e, nil
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if ref := m.unresolvedImage(id); ref != "" {
		if err := m.migrateRuntimeImage(id, ref, e); err != nil {
			return nil, errImageMigration
		}
	}

	if e.recovered.Load() {
		return e, nil
	}

	if e.InstallerCleanupPending {
		if err := m.recoverInstaller(id, e); err != nil {
			return nil, fmt.Errorf("%w: %w", errInstallerRecovery, err)
		}
	}

	if err := m.recoverCommittedRestore(id, e); err != nil {
		return nil, fmt.Errorf("%w: %w", errRestoreRecovery, err)
	}

	if err := m.cleanInterruptedRestoreStages(m.ctx, id); err != nil {
		return nil, fmt.Errorf("%w: %w", errRestoreRecovery, err)
	}

	e.recovered.Store(true)

	return e, nil
}

func (m *Manager) persist(id string, e *entry) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}

	return agentidentity.WritePrivate(filepath.Join(m.root(id), "state.json"), data)
}

func powerTransition(state model.RuntimeState) bool {
	return state == model.RuntimeStateStarting || state == model.RuntimeStateStopping || state == model.RuntimeStateRestarting
}

// Execute starts a bounded asynchronous operation, or returns current Docker state.
func (m *Manager) Execute(ctx context.Context, d model.Deployment, q model.RuntimeRequest) (result model.RuntimeStatus, resultErr error) {
	if !m.maintenance.TryRLock() {
		return model.RuntimeStatus{}, errors.New("node cleanup is in progress; retry after it finishes")
	}

	release := true
	defer func() {
		if release {
			m.maintenance.RUnlock()
		}
	}()

	if err := ctx.Err(); err != nil {
		return model.RuntimeStatus{}, err
	}

	if !utils.IsValidResourceID(q.ServerID) || q.ServerID != d.ServerID {
		return model.RuntimeStatus{}, errors.New("invalid server identity")
	}

	defer func() {
		if resultErr == nil && q.Action == model.ServerActionStatus {
			result.Crashes, result.CrashMonitorError = m.crashSnapshot(q.ServerID)
		}
	}()

	if d.Ember.Installer.IsSteamCMD() {
		defer func() { result.SteamCMD = true }()

		if (q.Action == model.ServerActionInstall || q.Action == model.ServerActionUpdate || q.Action == model.ServerActionReinstall) && !m.SupportsSteamCMD() {
			return model.RuntimeStatus{}, errors.New("SteamCMD installer unavailable on this Spark")
		}
	}

	if q.Action == model.ServerActionReinstall && q.Content != "" && q.Content != "keep" && q.Content != "clean" {
		return model.RuntimeStatus{}, errors.New("invalid reinstall mode")
	}

	if q.Action == model.ServerActionMetrics {
		usage, err := m.Measure(ctx, d)

		busy, fileSystemBusy := true, true
		if state, loadErr := m.loadState(d.ServerID); err == nil && loadErr == nil && state.mu.TryLock() {
			busy, fileSystemBusy = state.Status.Busy, state.Status.FileSystemBusy
			state.mu.Unlock()
		}

		return model.RuntimeStatus{ServerID: d.ServerID, State: usage.State, Busy: busy, FileSystemBusy: fileSystemBusy, Metrics: &usage}, err
	}

	e, err := m.load(q.ServerID)
	if err != nil {
		if q.Action == model.ServerActionStatus && (errors.Is(err, errInstallerRecovery) || errors.Is(err, errImageMigration) || m.unresolvedImage(q.ServerID) != "") {
			if m.unresolvedImage(q.ServerID) != "" {
				err = errImageMigration
			}

			return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateUnknown, Busy: true, FileSystemBusy: true, Error: err.Error(), ErrorCode: runtimeErrorCode(err)}, nil
		}

		if q.Action == model.ServerActionStatus && errors.Is(err, errRestoreRecovery) {
			return model.RuntimeStatus{ServerID: q.ServerID, State: model.RuntimeStateUnknown, Error: err.Error(), ErrorCode: runtimeErrorCode(err)}, nil
		}

		return model.RuntimeStatus{}, err
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	// Older state files only recorded the failed operation and installation flag.
	if !e.Installed && d.Ember.Installer.IsSteamCMD() && e.Status.Operation == model.ServerActionUpdate && !e.Status.Busy && e.Status.OperationState != model.OperationSucceeded && !e.UpdateIncomplete {
		e.UpdateIncomplete = true
		if err := m.persist(q.ServerID, e); err != nil {
			return model.RuntimeStatus{}, err
		}
	}
	defer func() {
		result.UpdateIncomplete = e.UpdateIncomplete
		result.RuntimeRecoveryPending = e.PendingRuntimeUpdate != nil && !e.Status.Busy

		result.CanUpdateRuntime = e.Installed && !e.UpdateIncomplete && !result.RuntimeRecoveryPending

		if resultErr != nil {
			return
		}

		// A retried power request can return the completed operation instead
		// of a transition. Both replies replace the panel's last status.
		switch q.Action {
		case model.ServerActionStatus, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill:
			var app uint32
			if d.Ember.Installer.IsSteamCMD() {
				app = d.Ember.Installer.AppID
			}

			trackGame := powerTransition(result.State) || (result.State == model.RuntimeStateRunning && !result.Busy)
			result.GameUpdateAvailable = m.steam.observe(q.ServerID, app, app != 0 && trackGame && m.SupportsSteamCMD(), time.Now())
			result.RuntimeUpdateAvailable = m.runtimeUpdateAvailable(d, e, result)
		}
	}()

	if e.UpdateIncomplete && (q.Action == model.ServerActionInstall || q.Action == model.ServerActionStart || q.Action == model.ServerActionRestart || q.Action == model.ServerActionUpdateRuntime) {
		return model.RuntimeStatus{}, errors.New("game update incomplete; retry update or reinstall")
	}

	if transfer, err := m.localTransfer(q.ServerID); err != nil {
		return model.RuntimeStatus{}, err
	} else if transfer != nil && !transfer.allowsOperations() {
		if q.Action != model.ServerActionStatus && q.Action != model.ServerActionLogs {
			return model.RuntimeStatus{}, errors.New("server is locked for a Spark transfer")
		}

		if q.Action == model.ServerActionStatus {
			status, err := m.observe(ctx, d, e)
			status.Busy = transfer.State != model.JobStateRetired && transfer.State != model.JobStateDiscarded
			status.FileSystemBusy = true
			status.Progress, status.Operation, status.OperationID = "Spark transfer: "+string(transfer.State), model.ServerActionTransfer, transfer.ID
			status.Error = transfer.Error

			return status, err
		}
	}

	if q.Action == model.ServerActionStatus {
		if e.Status.Busy {
			status := e.Status
			status.LogObservation, _, _ = m.logSnapshot(d.ServerID)

			return status, nil
		}

		status, err := m.observe(ctx, d, e)
		if err != nil {
			if e.PendingRuntimeUpdate != nil {
				status = e.Status
				status.State, status.Ready = model.RuntimeStateUnknown, false

				return status, nil
			}

			return model.RuntimeStatus{}, err
		}

		e.Status.State, e.Status.Ready = status.State, status.Ready
		e.Status.ContainerAbsent = status.ContainerAbsent
		e.Status.ActiveRevision, e.Status.VerifiedDiskMB = status.ActiveRevision, status.VerifiedDiskMB
		e.Status.RunningResources = status.RunningResources
		e.Status.LogObservation = status.LogObservation
		e.Status.DiskQuotaEnforced = status.DiskQuotaEnforced
		e.Status.DiskQuotaError = status.DiskQuotaError
		e.Status.DiskQuotaErrorCode = status.DiskQuotaErrorCode
		e.Status.RestartRequired = status.RestartRequired

		return e.Status, nil
	}

	if q.Action == model.ServerActionLogs {
		name, lookupErr := m.consoleContainer(ctx, d.ServerID, e.pendingConsole(), false)

		result := e.Status
		if lookupErr == nil && name != "" {
			result.Logs, err = m.containers().ContainerLogs(ctx, name, LogWindow{Tail: consolePreloadLines})
			return result, err
		}

		data, err := m.retainedConsole(ctx, d.ServerID, e, lookupErr)
		if err != nil {
			return model.RuntimeStatus{}, err
		}

		if data == nil {
			result.Logs = "Installer output is not available yet."
			return result, nil
		}

		result.Logs = string(data)

		return result, nil
	}

	if q.Action == model.ServerActionCommand {
		if q.Content == "" || len(q.Content) > 4096 || strings.ContainsAny(q.Content, "\r\n\x00") {
			return model.RuntimeStatus{}, errors.New("console command must be a single line of at most 4096 bytes")
		}

		state, err := m.inspect(ctx, d.ServerID)
		if err != nil {
			return model.RuntimeStatus{}, err
		}

		if state != "running" {
			return model.RuntimeStatus{}, errors.New("server is not running")
		}

		input, ok := m.hostProvider().(interface {
			Input(context.Context, string, string) error
		})
		if !ok {
			return model.RuntimeStatus{}, errors.New("console input is unavailable")
		}

		if err := input.Input(ctx, container(d.ServerID), q.Content); err != nil {
			return model.RuntimeStatus{}, err
		}

		return e.Status, nil
	}

	switch q.Action {
	case model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionUpdateRuntime, model.ServerActionReinstall, model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionDelete, model.ServerActionBackup, model.ServerActionRestore:
	default:
		return model.RuntimeStatus{}, errors.New("unsupported runtime operation")
	}

	if !utils.IsValidResourceID(q.OperationID) {
		return model.RuntimeStatus{}, errors.New("operation ID is required")
	}

	if q.OperationID == e.Status.OperationID {
		return e.Status, nil
	}

	if e.Status.Busy {
		if (q.Action == model.ServerActionStop || q.Action == model.ServerActionKill) && (e.Status.Operation == model.ServerActionInstall || e.Status.Operation == model.ServerActionReinstall || e.Status.Operation == model.ServerActionUpdate) {
			e.interrupted = true
			cancel := e.cancel
			e.mu.Unlock()

			stop := ContainerStop{ServerID: d.ServerID, Installer: true, TimeoutSeconds: 10}
			if q.Action == model.ServerActionKill {
				stop.Signal, stop.TimeoutSeconds = "SIGKILL", 0
			}
			// Cleanup removes the container even if stopping fails or preparation
			// has not created it yet. Keep it until then to preserve its output.
			_ = m.containers().StopContainer(ctx, stop)

			cancel()
			e.mu.Lock()

			return e.Status, nil
		}

		return model.RuntimeStatus{}, errors.New("another server operation is in progress")
	}

	if e.PendingRuntimeUpdate != nil && q.Action != model.ServerActionStop && q.Action != model.ServerActionKill && q.Action != model.ServerActionDelete {
		return model.RuntimeStatus{}, errRuntimeUnconfirmed
	}

	if q.Action.LocksFileSystem() {
		if err := e.drainFolderWalk(ctx); err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	if q.Action.LocksFileSystem() && e.searching {
		return model.RuntimeStatus{}, errors.New("wait for the filename search to finish")
	}

	if q.Action.LocksFileSystem() && m.fileOperations.Active(q.ServerID) {
		return model.RuntimeStatus{}, errors.New("wait for extraction to finish or cancel it before starting this server operation")
	}

	if q.Action == model.ServerActionRestore && !backupName(q.Content) {
		return model.RuntimeStatus{}, errors.New("select a valid backup")
	}

	// A failed maintenance retry may have no installed game or container.
	// Only an installed SteamCMD game can be updated while running.
	liveUpdate := q.Action == model.ServerActionUpdate && e.Installed && d.Ember.Installer.IsSteamCMD()
	if q.Action == model.ServerActionRestore || q.Action == model.ServerActionInstall || q.Action == model.ServerActionReinstall || (q.Action == model.ServerActionUpdate && !liveUpdate) {
		if err := m.backupStopped(ctx, d.ServerID); err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	if !e.Installed && q.Action != model.ServerActionInstall && q.Action != model.ServerActionDelete && q.Action != model.ServerActionRestore {
		maintenance := q.Action == model.ServerActionUpdate || q.Action == model.ServerActionReinstall
		if !maintenance || (!e.UpdateIncomplete && !e.Status.FailedMaintenance()) {
			return model.RuntimeStatus{}, errors.New("install the server first")
		}
	}

	if q.Action == model.ServerActionInstall && e.Installed {
		return model.RuntimeStatus{}, errors.New("server is already installed")
	}

	phase := map[model.ServerAction]model.RuntimeState{model.ServerActionInstall: model.RuntimeStateInstalling, model.ServerActionUpdate: model.RuntimeStateUpdating, model.ServerActionReinstall: model.RuntimeStateReinstalling, model.ServerActionStart: model.RuntimeStateStarting, model.ServerActionStop: model.RuntimeStateStopping, model.ServerActionRestart: model.RuntimeStateRestarting, model.ServerActionKill: model.RuntimeStateStopping, model.ServerActionDelete: model.RuntimeStateDeleting}[q.Action]
	switch {
	case liveUpdate, q.Action == model.ServerActionRestart, q.Action == model.ServerActionBackup, q.Action == model.ServerActionUpdateRuntime:
		status, err := m.observe(ctx, d, e)
		if err != nil {
			return model.RuntimeStatus{}, err
		}

		if !status.StoppedOrReady() {
			if q.Action == model.ServerActionUpdateRuntime {
				return model.RuntimeStatus{}, errors.New("wait for the server to finish starting or stop it before updating the runtime image")
			}

			return model.RuntimeStatus{}, errors.New("wait for the server to finish starting or stop it before this operation")
		}

		if q.Action == model.ServerActionBackup || q.Action == model.ServerActionUpdateRuntime {
			phase = status.State
		}
	case q.Action == model.ServerActionRestore:
		phase = model.RuntimeStateStopped
	}

	e.uploadQuotaMB = nil

	e.hostConsole = nil

	// With a journal, the saved Stop/Kill operation is cancellation intent.
	// Keep both until Docker confirms shutdown, including across Spark restarts.
	previousStatus, journal := e.Status, e.PendingRuntimeUpdate
	if q.Action == model.ServerActionDelete {
		e.PendingRuntimeUpdate = nil
	}

	e.Status = model.RuntimeStatus{ServerID: q.ServerID, State: phase, OperationID: q.OperationID, Operation: q.Action, OperationState: model.OperationQueued, Progress: "Queued", Busy: true, FileSystemBusy: q.Action.LocksFileSystem()}

	if powerTransition(phase) {
		e.Status.RestartRequired = previousStatus.RestartRequired
	}

	if err := m.persist(q.ServerID, e); err != nil {
		if errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
			// The new intent is already visible, but no worker was launched.
			e.Status.Busy, e.Status.FileSystemBusy = false, false
			e.Status.OperationState, e.Status.Progress = model.OperationFailed, "Failed"
			e.Status.Error, e.Status.ErrorCode = "could not synchronize runtime state", model.RuntimeOperationFailed
		} else {
			e.Status, e.PendingRuntimeUpdate = previousStatus, journal
		}

		return model.RuntimeStatus{}, err
	}

	if err := m.launchOperation(d, q, e); err != nil {
		return model.RuntimeStatus{}, err
	}

	release = false

	return e.Status, nil
}

// The caller holds e.mu and hands its maintenance read lock to the worker on success.
func (m *Manager) launchOperation(d model.Deployment, q model.RuntimeRequest, e *entry) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()

		e.Status.Busy, e.Status.FileSystemBusy = false, false

		return errors.New("runtime is shutting down")
	}

	m.wg.Add(1)

	m.mu.Unlock()
	operationCtx, cancel := context.WithTimeout(m.ctx, 45*time.Minute)
	e.cancel = cancel

	e.interrupted = false
	go m.run(operationCtx, cancel, d, q, e)

	return nil
}

func (m *Manager) progress(_ string, e *entry, text string) {
	e.mu.Lock()
	e.Status.Progress = text
	e.Status.WorkProgress = nil
	e.Status.OperationState = model.OperationRunning
	e.mu.Unlock()
}

func (m *Manager) run(ctx context.Context, cancel context.CancelFunc, d model.Deployment, q model.RuntimeRequest, e *entry) {
	defer m.maintenance.RUnlock()
	defer m.wg.Done()
	defer cancel()

	var err error

	var update runtimeOutcome

	switch q.Action {
	case model.ServerActionUpdateRuntime:
		update, err = m.updateRuntime(ctx, d, e)
	case model.ServerActionUpdate, model.ServerActionReinstall:
		err = m.reinstallMode(ctx, d, e, q.Action, q.Action == model.ServerActionReinstall && q.Content == "clean")
	case model.ServerActionBackup:
		archiveID := q.OperationID
		if q.ArchiveID != "" {
			if !utils.IsValidResourceID(q.ArchiveID) {
				err = errors.New("invalid backup artifact identity")
				break
			}

			archiveID = q.ArchiveID
		}

		err = m.backup(ctx, d, archiveID, e, q.BackupOptions)
	case model.ServerActionRestore:
		if q.BackupSource != nil {
			err = m.downloadBackup(ctx, d, q.Content, q.BackupSource, e)
		}

		if err == nil {
			err = m.restoreBackup(ctx, d, q.Content, e)
		}
	default:
		err = m.perform(ctx, d, q.Action, e)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.Status.Busy, e.Status.FileSystemBusy = e.InstallerCleanupPending, e.InstallerCleanupPending
	if e.InstallerCleanupPending {
		e.recovered.Store(false)
	}

	e.Status.Progress = "Complete"
	e.Status.OperationState = model.OperationSucceeded

	if err != nil {
		code := runtimeErrorCode(err)
		if code == model.RuntimeQuotaUnavailable {
			e.Status.DiskQuotaError, e.Status.DiskQuotaErrorCode = err.Error(), code
		} else {
			e.Status.Error, e.Status.ErrorCode = err.Error(), code
		}

		e.Status.Progress = "Failed"
		e.Status.OperationState = model.OperationFailed
	}

	if e.interrupted {
		e.Status.Error = "Installation interrupted by request."
		e.Status.ErrorCode = model.RuntimeOperationInterrupted
		e.Status.OperationState = model.OperationInterrupted
		e.Status.Progress = "Interrupted"
	}

	observeCtx, observeCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer observeCancel()

	status, observeErr := m.observe(observeCtx, d, e)
	if observeErr == nil {
		e.Status.State, e.Status.Ready = status.State, status.Ready
		e.Status.ContainerAbsent = status.ContainerAbsent
		e.Status.ActiveRevision, e.Status.VerifiedDiskMB = status.ActiveRevision, status.VerifiedDiskMB
		e.Status.RunningResources = status.RunningResources
		e.Status.RestartRequired = status.RestartRequired

		e.Status.DiskQuotaEnforced = status.DiskQuotaEnforced
		if e.Status.DiskQuotaErrorCode == "" {
			e.Status.DiskQuotaError = status.DiskQuotaError
			e.Status.DiskQuotaErrorCode = status.DiskQuotaErrorCode
		}
	} else {
		// Observation refreshes telemetry; it cannot invalidate a verified
		// update (or an unchanged pull). A later status poll retries it.
		e.Status.State, e.Status.Ready = model.RuntimeStateUnknown, false
		if e.Status.Error == "" && update.result == "" {
			e.Status.Error = "could not inspect Docker state"
			e.Status.ErrorCode = model.RuntimeDockerFailed
			e.Status.OperationState = model.OperationFailed
		}
	}

	if q.Action == model.ServerActionDelete && err == nil {
		e.Status.State = model.RuntimeStateDeleted
	}

	// observe may persist quota observations. Publish a successful selection
	// and its result only after observation, in the same atomic state write.
	var persistErr error

	if e.cancelingRuntimeUpdate() {
		if observeErr == nil && status.State == model.RuntimeStateStopped {
			persistErr = m.persistImageState(d.ServerID, e, e.RuntimeImageRef, e.RuntimeImageID, nil)
		} else {
			if err == nil {
				e.Status.Error, e.Status.ErrorCode = errRuntimeUnconfirmed.Error(), model.RuntimeOperationFailed
				e.Status.OperationState, e.Status.Progress = model.OperationFailed, "Failed"
			}

			persistErr = m.persist(d.ServerID, e)
		}
	} else if q.Action == model.ServerActionUpdateRuntime && !errors.Is(err, errRuntimeUnconfirmed) && (update.result != "" || m.ctx.Err() == nil) {
		if update.result != "" {
			e.Status.RuntimeUpdateResult = update.result
			e.Status.Progress = runtimeUpdateProgress(update.result)
		}

		if update.id == "" {
			update.ref, update.id = e.RuntimeImageRef, e.RuntimeImageID
		}

		persistErr = m.persistImageState(d.ServerID, e, update.ref, update.id, nil)
	} else {
		persistErr = m.persist(d.ServerID, e)
	}

	if persistErr != nil {
		e.Status.RuntimeUpdateResult = ""
		e.Status.Error = "could not persist runtime state"
		e.Status.ErrorCode = model.RuntimeOperationFailed
		e.Status.OperationState = model.OperationFailed
		e.Status.Progress = "Failed"
	}
}

// ConfirmServerAbsent is a read-only check when no saved configuration can
// establish ownership. Never remove orphaned files or containers by name alone.
func (m *Manager) ConfirmServerAbsent(ctx context.Context, id string) error {
	if !utils.IsValidResourceID(id) {
		return errors.New("invalid server identity")
	}

	if _, err := os.Lstat(m.root(id)); err == nil {
		return errors.New("server directory remains without saved configuration; operator recovery required")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	found, err := m.containers().HasServerContainers(ctx, id)
	if err != nil {
		return err
	}

	if found {
		return errors.New("server container remains without saved configuration; operator recovery required")
	}

	return nil
}

func (m *Manager) inspect(ctx context.Context, id string) (string, error) {
	state, err := m.containers().ContainerStatus(ctx, container(id))
	if errors.Is(err, ErrContainerNotFound) {
		return "missing", nil
	}

	return state, err
}

func (m *Manager) observe(ctx context.Context, d model.Deployment, e *entry) (model.RuntimeStatus, error) {
	observation, ready, monitored := m.logSnapshot(d.ServerID)

	var state string

	var err error

	if monitored {
		var source ProcessState

		source, err = observeProcess(ctx, m.containers(), container(d.ServerID))

		state = source.Status
		if execution := source.executionID(); execution != observation.Executions[model.LogRuntime] {
			ready = false

			if execution != "" {
				observation.Executions[model.LogRuntime] = execution
			}

			m.wakeLogMonitor(d.ServerID)
		}
	} else {
		state, err = m.inspect(ctx, d.ServerID)
	}

	if err != nil {
		return model.RuntimeStatus{}, err
	}

	status := model.RuntimeStatus{ServerID: d.ServerID, State: model.RuntimeState(state)}

	status.LogObservation = observation
	if d.Configuration.DiskMB > 0 && m.Quota == nil {
		status.DiskQuotaError = m.quotaUnavailable
		if status.DiskQuotaError != "" {
			status.DiskQuotaErrorCode = model.RuntimeQuotaUnavailable
		}
	}

	if volume, err := m.volume(d.ServerID); err == nil && m.Quota != nil {
		if err := m.Quota.Verify(ctx, volume, d.Configuration.DiskMB); err == nil {
			status.VerifiedDiskMB = &d.Configuration.DiskMB
			if old := e.LastVerifiedQuotaMB; old == nil || *old != d.Configuration.DiskMB {
				e.LastVerifiedQuotaMB = status.VerifiedDiskMB
				if err := m.persist(d.ServerID, e); err != nil {
					e.LastVerifiedQuotaMB = old
					return model.RuntimeStatus{}, err
				}
			}

			status.DiskQuotaEnforced = d.Configuration.DiskMB > 0
		} else {
			if d.Configuration.DiskMB > 0 {
				status.DiskQuotaError, status.DiskQuotaErrorCode = err.Error(), model.RuntimeQuotaUnavailable
			}
			// A staged limit can differ from the live volume. Reverify the
			// prior observation rather than reporting the staged size as applied.
			if old := e.LastVerifiedQuotaMB; old != nil && *old != d.Configuration.DiskMB && m.Quota.Verify(ctx, volume, *old) == nil {
				status.VerifiedDiskMB = old
			}
		}
	}

	if m.Quota == nil && e.AccountedDiskMB != nil && *e.AccountedDiskMB == d.Configuration.DiskMB && e.Revision == model.ContainerRevision(d) {
		status.VerifiedDiskMB = e.AccountedDiskMB
	}

	if state == "missing" {
		status.ContainerAbsent = true

		status.State = model.RuntimeStateNotInstalled
		if e.Installed {
			status.State = model.RuntimeStateStopped
		}

		if e.Status.State == model.RuntimeStateDeleted {
			status.State = model.RuntimeStateDeleted
		}
	}

	if state == "exited" || state == "created" {
		status.State = model.RuntimeStateStopped
	}

	if state == "running" {
		if e.Revision == "" {
			// Adopt the previously saved configuration for containers created
			// before revision tracking existed, before staging a replacement.
			e.Revision = model.ContainerRevision(d)
			if err := m.persist(d.ServerID, e); err != nil {
				return model.RuntimeStatus{}, err
			}
		}

		active := e.RunningResources
		if active == nil && e.Revision == model.ContainerRevision(d) {
			active = d.Configuration.RunningResources()
		}

		if active != nil {
			observed := *active

			observed.DiskMB = status.VerifiedDiskMB
			if m.Quota == nil {
				observed.DiskMB = e.AccountedDiskMB
			}

			status.RunningResources = &observed
		}

		status.ActiveRevision = e.Revision
		status.RestartRequired = e.Revision != model.ContainerRevision(d)
		status.Ready = (d.Ember.Ready == "" && d.Ember.Readiness == nil) || ready
	}

	return status, nil
}

func (m *Manager) perform(ctx context.Context, d model.Deployment, action model.ServerAction, e *entry) error {
	switch action {
	case model.ServerActionInstall:
		return m.install(ctx, d, e)
	case model.ServerActionStart:
		return m.start(ctx, d, e)
	case model.ServerActionRestart:
		if err := m.stop(ctx, d); err != nil {
			return err
		}

		return m.start(ctx, d, e)
	case model.ServerActionStop:
		return m.stop(ctx, d)
	case model.ServerActionKill:
		state, err := m.inspect(ctx, d.ServerID)
		if err != nil {
			return err
		}

		if state == "missing" || state == "exited" || state == "created" {
			return nil
		}

		return m.withRestartDisabled(ctx, d.ServerID, func() error {
			return m.containers().StopContainer(ctx, ContainerStop{ServerID: d.ServerID, Signal: "SIGKILL"})
		})
	case model.ServerActionDelete:
		defer m.folderSizes.Invalidate(d.ServerID, ".")

		m.stopLogMonitor(d.ServerID)
		m.progress(d.ServerID, e, "Removing containers")

		for _, name := range []string{container(d.ServerID) + "-install", container(d.ServerID)} {
			if err := m.containers().RemoveContainer(ctx, name, true); err != nil && !errors.Is(err, ErrContainerNotFound) {
				return err
			}
		}

		// Backups have an independent lifetime. Keep their directory and the
		// saved runtime identity so retained archives remain readable on retries.
		for _, name := range []string{"data", "restore-previous"} {
			if err := m.removeGameData(ctx, filepath.Join(m.root(d.ServerID), name)); err != nil {
				return err
			}
		}

		if err := m.cleanInterruptedRestoreStages(ctx, d.ServerID); err != nil {
			return err
		}

		e.mu.Lock()
		e.closeUploads()
		e.Installed, e.UpdateIncomplete = false, false
		e.RuntimeImageRef, e.RuntimeImageID = "", ""
		e.Revision = ""
		e.RunningResources = nil
		e.LastVerifiedQuotaMB = nil
		e.AccountedDiskMB = nil
		e.mu.Unlock()

		return m.forgetCrashes(d.ServerID)
	}

	return errors.New("unsupported runtime operation")
}

func environment(d model.Deployment) map[string]string {
	env := model.BuiltinEnvironment()
	for key, value := range d.Configuration.Variables {
		env[key] = value
	}

	if d.Configuration.ServerPort != nil {
		env["SERVER_PORT"] = ""
		if *d.Configuration.ServerPort != 0 {
			env["SERVER_PORT"] = strconv.Itoa(*d.Configuration.ServerPort)
		}
	} else if len(d.Configuration.Ports) > 0 {
		// Compatibility for deployed snapshots and explicitly unreviewed schema-1 Embers.
		env["SERVER_PORT"] = strconv.Itoa(d.Configuration.Ports[0].ContainerPort)
	}

	env["SERVER_IP"] = "0.0.0.0"
	env["SERVER_MEMORY"] = strconv.FormatInt(d.Configuration.MemoryMB, 10)
	env["SERVER_CPU"] = strconv.FormatFloat(d.Configuration.CPULimit*100, 'f', -1, 64)
	env["SERVER_THREADS"] = ""
	env["SERVER_DISK"] = strconv.FormatInt(d.Configuration.DiskMB, 10)
	env["SERVER_SWAP"] = "0"

	return env
}

func (m *Manager) volume(id string) (string, error) {
	return filepath.Abs(filepath.Join(m.root(id), "data"))
}

func (m *Manager) install(ctx context.Context, d model.Deployment, e *entry) error {
	if err := m.pullInstallImages(ctx, d, e); err != nil {
		return err
	}

	return m.installWithPreparedImages(ctx, d, e)
}

func (m *Manager) installWithPreparedImages(ctx context.Context, d model.Deployment, e *entry) error {
	defer m.folderSizes.Invalidate(d.ServerID, ".")

	volume, err := m.volume(d.ServerID)
	if err != nil {
		return err
	}

	if strings.ContainsAny(volume, ",\n") {
		return errors.New("runtime path cannot contain commas or newlines")
	}

	if err := os.MkdirAll(volume, 0700); err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	seccomp, err := m.seccompPath()
	if err != nil {
		return err
	}
	// A failed installer keeps its files. Explicit retry reruns its script in that directory.
	if installer := d.Ember.Installer; installer != nil {
		if m.namespace != nil {
			if err := m.AllowDockerTraversal(ctx, m.root(d.ServerID)); err != nil {
				return err
			}
			// The installer runs as namespace root, including on an explicit retry.
			if err := os.Lchown(volume, m.namespace.uid, m.namespace.gid); err != nil {
				return err
			}
		}

		if err := m.markInstallerContainer(d.ServerID, e, true); err != nil {
			return err
		}

		name := container(d.ServerID) + "-install"
		if err := m.containers().RemoveContainer(ctx, name, true); err != nil && !errors.Is(err, ErrContainerNotFound) {
			return err
		}

		m.progress(d.ServerID, e, "Running Ember installer")

		image := installerImage(installer)
		output, runErr := m.containers().RunInstaller(ctx, InstallerContainerSpec{Deployment: d, Volume: volume, SeccompProfile: seccomp, Image: image})
		m.rememberImage(d.ServerID, image, e)

		err = runErr
		if runErr != nil {
			err = &runtimeFailure{code: model.RuntimeInstallerFailed, cause: runErr, message: "The installer script failed. Review the installer output for details."}
		}

		if logs, ok := m.hostProvider().(interface {
			TimestampedLogs(context.Context, string) (string, error)
		}); ok {
			capture, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if timestamped, captureErr := logs.TimestampedLogs(capture, container(d.ServerID)+"-install"); captureErr == nil {
				output = timestamped
			}

			cancel()
		}

		logErr := writeAtomic(filepath.Join(m.root(d.ServerID), "installer.log"), []byte(output), 0600)
		m.drainInstallerLogs(d.ServerID)

		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		cleanupErr := m.containers().RemoveContainer(cleanup, name, true)

		stop()

		if cleanupErr != nil && !errors.Is(cleanupErr, ErrContainerNotFound) {
			return errors.Join(err, cleanupErr)
		}

		if persistErr := m.markInstallerContainer(d.ServerID, e, false); persistErr != nil {
			return errors.Join(err, persistErr)
		}

		if err != nil {
			return err
		}

		if logErr != nil {
			return errors.New("could not save installer output")
		}
	}

	m.progress(d.ServerID, e, "Applying configuration and file ownership")

	if err := configure(volume, d); err != nil {
		return err
	}

	if err := m.Ownership(volume, d.Ember.User); err != nil {
		return err
	}

	if err := m.checkDiskAllocation(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	e.mu.Lock()
	if e.interrupted || ctx.Err() != nil {
		e.mu.Unlock()
		return context.Canceled
	}

	e.Installed, e.UpdateIncomplete = true, false

	if d.Ember.Installer.IsSteamCMD() {
		m.steam.invalidate(d.Ember.Installer.AppID)
	}
	e.mu.Unlock()

	return nil
}

func (m *Manager) start(ctx context.Context, d model.Deployment, e *entry) error {
	return m.startImage(ctx, d, e, "")
}

func (m *Manager) startImage(ctx context.Context, d model.Deployment, e *entry, imageID string) error {
	env := environment(d)

	// Previously saved deployments can still contain Windows line endings.
	template := utils.NormalizeCRLF(d.Ember.Startup)

	startup, err := model.Startup(template, env)
	if err != nil {
		return err
	}

	if _, err := os.Lstat(filepath.Join(m.root(d.ServerID), "restore-previous")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("previous restore data requires operator recovery before starting")
	}

	state, err := m.inspect(ctx, d.ServerID)
	if err != nil {
		return err
	}

	if state == "running" {
		volume, err := m.volume(d.ServerID)
		if err != nil {
			return err
		}

		return m.resizeMountedQuota(ctx, volume, d.Configuration.DiskMB)
	}

	if imageID == "" {
		imageID, err = m.launchImage(ctx, d, e)
		if err != nil {
			return err
		}
	}

	if state != "missing" {
		if err := m.containers().RemoveContainer(ctx, container(d.ServerID), false); err != nil {
			return err
		}
	}

	volume, err := m.volume(d.ServerID)
	if err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	if err := m.checkDiskAllocation(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	if err := configure(volume, d); err != nil {
		return err
	}

	if err := m.Ownership(volume, d.Ember.User); err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	seccomp, err := m.seccompPath()
	if err != nil {
		return err
	}

	if err := m.AllowDockerTraversal(ctx, m.root(d.ServerID)); err != nil {
		return err
	}

	env["STARTUP"] = startup
	if d.Ember.StartupMode == model.StartupImage {
		// Wings gives the image the template; its launcher handles expansion.
		env["STARTUP"] = template
	}
	// Images may launch their own Tini beneath Docker's PID 1 init process.
	env["TINI_SUBREAPER"] = "1"

	spec := GameContainerSpec{Deployment: d, ImageID: imageID, Volume: volume, SeccompProfile: seccomp, Startup: startup, Environment: env}
	if d.Configuration.GameIntegration && m.GameIntegrationMount != nil {
		directory, err := m.GameIntegrationMount(d.ServerID)
		if err != nil {
			return err
		}

		if !filepath.IsAbs(directory) || strings.ContainsAny(directory, ",\x00") || d.Ember.WorkDir == "/run" || strings.HasPrefix(d.Ember.WorkDir, "/run/campfire-game") {
			return errors.New("invalid game integration mount")
		}

		spec.IntegrationDirectory = directory
		env["CAMPFIRE_GAME_SOCKET"] = "/run/campfire-game/publish.sock"
	}

	m.progress(d.ServerID, e, "Creating container")

	if err := m.containers().CreateGame(ctx, spec); err != nil {
		return err
	}

	err = m.containers().StartContainer(ctx, container(d.ServerID))
	if err == nil {
		e.mu.Lock()
		if e.PendingRuntimeUpdate == nil {
			e.selectImage(d.Configuration.Image, imageID)
		}

		e.Revision = model.ContainerRevision(d)
		e.RunningResources = d.Configuration.RunningResources()

		e.AccountedDiskMB = nil
		if m.Quota == nil {
			e.AccountedDiskMB = &d.Configuration.DiskMB
		}
		e.mu.Unlock()
	}

	return err
}

func (m *Manager) stop(ctx context.Context, d model.Deployment) error {
	signal, err := model.StopSignal(d.Ember.Stop)
	if err != nil {
		return err
	}

	state, err := m.inspect(ctx, d.ServerID)
	if err != nil {
		return err
	}

	if state == "missing" || state == "exited" || state == "created" {
		return nil
	}

	return m.stopActive(ctx, d, state, signal)
}

func (m *Manager) stopActive(ctx context.Context, d model.Deployment, state, signal string) error {
	var sendCommand func() error

	if state == "running" && d.Ember.Stop != "" && !strings.HasPrefix(d.Ember.Stop, "^") {
		input, ok := m.hostProvider().(interface {
			Input(context.Context, string, string) error
		})
		if !ok {
			return errors.New("ember stop command requires console input")
		}

		command, err := StopCommand(d)
		if err != nil {
			return err
		}

		sendCommand = func() error { return input.Input(ctx, container(d.ServerID), command) }
	}

	return m.withRestartDisabled(ctx, d.ServerID, func() error { return m.stopGame(ctx, d.ServerID, signal, sendCommand) })
}

func (m *Manager) stopGame(ctx context.Context, id, signal string, sendCommand func() error) error {
	stop := ContainerStop{ServerID: id, TimeoutSeconds: 30}

	if sendCommand != nil {
		if err := sendCommand(); err != nil {
			// A crash between inspect and attach must not prevent a manual stop.
			return m.containers().StopContainer(ctx, stop)
		}

		deadline := time.NewTimer(30 * time.Second)
		defer deadline.Stop()

		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()

		waiting := true
		for waiting {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-deadline.C:
				waiting = false
			case <-ticker.C:
				state, err := m.inspect(ctx, id)
				if err != nil {
					return err
				}

				if state == "missing" || state == "exited" || state == "created" {
					return nil
				}

				if state != "running" {
					waiting = false
				}
			}
		}
	}

	stop.Signal = signal

	return m.containers().StopContainer(ctx, stop)
}
