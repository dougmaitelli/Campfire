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
	"sync"
	"sync/atomic"

	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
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
		m.initLocalHost(ctx)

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
			if e.Status.Operation.IsInstallerAction() || e.Status.Operation == model.ServerActionRestore {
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

func (m *Manager) volume(id string) (string, error) {
	return filepath.Abs(filepath.Join(m.root(id), "data"))
}
