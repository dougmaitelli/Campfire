//go:build !production

package devmock

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/spark/runtime/fileops/diskusage"

	"gorm.io/gorm"
)

// Runtime implements the panel's real dispatch interfaces without opening network connections.
type Runtime struct {
	folderSizes   diskusage.Cache
	db            *gorm.DB
	mu            sync.Mutex
	games         *service.GameIntegrationService
	gameSessions  map[string]*gameSession
	compressions  map[string]mockCompression
	uploads       map[string]*mockUpload
	backupUploads map[string]*mockBackupUpload
	now           func() time.Time
	jobExamples   bool
}

type runtimeRecord struct {
	ServerID        string `gorm:"primaryKey"`
	SparkID         string
	Deployment      model.Deployment        `gorm:"serializer:json"`
	SteamBuild      uint64                  `gorm:"not null;default:0"`
	AppliedDiskMB   *int64                  // effective quota, or last startup allocation on accounting-only Sparks
	ActiveResources *model.RunningResources `gorm:"serializer:json"`
	ActiveRevision  string                  `gorm:"not null;default:''"`
	State           model.RuntimeState
	StartedAt       int64 `gorm:"not null;default:0"`
	StoppedAt       int64 `gorm:"not null;default:0"`
	OperationID     string
	Operation       model.ServerAction
	TransitionAt    int64 `gorm:"not null;default:0"`
	Logs            string
	LogCursor       int
	LogObservation  *model.LogObservation `gorm:"serializer:json"`
	Files           map[string]string     `gorm:"serializer:json"`
	FileModes       map[string]uint32     `gorm:"serializer:json"`
}

func newRecord(spark string, deployment model.Deployment) runtimeRecord {
	return runtimeRecord{ServerID: deployment.ServerID, SparkID: spark, Deployment: deployment, State: model.RuntimeStateNotInstalled, Logs: timestampLog("[Mock Spark] Configuration received. No Docker containers are used.\n"), Files: mockDeploymentFiles(deployment)}
}

func mockDeploymentFiles(deployment model.Deployment) map[string]string {
	if deployment.Ember.Installer.IsSteamCMD() {
		if deployment.Ember.Installer.AppID == 896660 {
			return map[string]string{".config/unity3d/IronGate/Valheim/worlds_local/Campfire.db": "Simulated Valheim world"}
		}

		return map[string]string{}
	}

	return mockFiles()
}

func timestampLog(content string) string {
	prefix := time.Now().UTC().Format(time.RFC3339Nano) + " "
	return prefix + strings.ReplaceAll(strings.TrimSuffix(content, "\n"), "\n", "\n"+prefix) + "\n"
}

const sampleArchiveName = "sample-server-pack.zip"

// Build the sample once from starter data, never from a user's edited files.
var sampleArchive = sync.OnceValue(func() string {
	record := runtimeRecord{Files: devfixture.Files()}
	if err := mockCompress(context.Background(), &record, model.FileRequest{Path: ".", Paths: []string{"config", "world"}, Destination: sampleArchiveName}); err != nil {
		panic(fmt.Sprintf("build mock archive fixture: %v", err))
	}

	return record.Files[sampleArchiveName]
})

func mockFiles() map[string]string {
	files := devfixture.Files()
	files[sampleArchiveName] = sampleArchive()

	return files
}

// Connected makes the dedicated offline fixture unavailable; newly created Sparks are simulated online.
func (r *Runtime) Connected(id string) bool { return id != "mock-offline" }

// Simulated identifies development nodes so their file-management limits are visible.
func (*Runtime) Simulated() bool { return true }

// SparkFeatures advertises the feature groups available in the simulator.
func (r *Runtime) SparkFeatures(id string) (int, string, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.Connected(id) {
		return 0, "", nil
	}

	version := "mock-dev"

	var client sparkClientRecord
	if err := r.db.Where("spark_id = ?", id).Take(&client).Error; err == nil {
		version = client.Version
	}

	features := []string{protocol.CapabilityConfigure, protocol.CapabilityLifecycle, protocol.CapabilityMetrics, protocol.CapabilityConsole, protocol.CapabilityLogAlerts, protocol.CapabilityFiles, protocol.CapabilityReinstall, protocol.CapabilitySteamCMD, protocol.CapabilityDiskQuota, protocol.CapabilityBackups, protocol.CapabilitySelfUpdate, protocol.CapabilityPrune}

	features = append(features, protocol.CapabilityRestartPolicy, protocol.CapabilityDiagnostics, protocol.CapabilityJobs)
	if r.games != nil && r.games.Media != nil {
		features = append(features, protocol.CapabilityGameIntegration)
	}

	if id == "mock-america" {
		features = slices.DeleteFunc(features, func(feature string) bool { return feature == protocol.CapabilityDiskQuota })
	}

	return protocol.ProtocolVersion, version, features
}

// SparkLogs opens the synthetic Spark log feed for development.
func (r *Runtime) SparkLogs(ctx context.Context, _ string, emit func(model.ConsoleEvent) error) error {
	if err := emit(model.ConsoleEvent{Ready: true}); err != nil {
		return err
	}

	if err := emit(model.ConsoleEvent{Content: "INFO · Mock Spark diagnostic sample\n"}); err != nil {
		return err
	}

	<-ctx.Done()

	return ctx.Err()
}

// ReadDiagnostics exposes deterministic synthetic host metrics in dev-mock mode only.
func (r *Runtime) ReadDiagnostics(_ context.Context, id string) (*model.SparkDiagnostics, error) {
	if !r.Connected(id) {
		return nil, errors.New("mock Spark is offline")
	}

	now := time.Now()

	return &model.SparkDiagnostics{ClockMS: now.UnixMilli(), Load1: new(0.75), LogicalCPUs: new(4), MemoryTotalBytes: new(uint64(16 << 30)), MemoryFreeBytes: new(uint64(6 << 30)), DiskAvailableBytes: new(uint64(30 << 30)), DiskTotalBytes: new(uint64(100 << 30)), DiskUsedBytes: new(uint64(68 << 30))}, nil
}

func (r *Runtime) load(ctx context.Context, spark, id string) (runtimeRecord, error) {
	if !r.Connected(spark) {
		return runtimeRecord{}, errors.New("mock Spark is offline")
	}

	var record runtimeRecord

	err := r.db.WithContext(ctx).Where("server_id = ? AND spark_id = ?", id, spark).Take(&record).Error

	baselineMissing := false

	if err == nil {
		// Existing mock databases and seed fixtures predate separate disk tracking.
		if record.AppliedDiskMB == nil && (record.State == model.RuntimeStateRunning || record.State == model.RuntimeStateStopped) {
			record.AppliedDiskMB = new(record.Deployment.Configuration.DiskMB)
			baselineMissing = true
		}

		if record.State == model.RuntimeStateRunning && record.ActiveResources == nil && (record.ActiveRevision == "" || record.ActiveRevision == model.ContainerRevision(record.Deployment)) {
			record.ActiveResources = record.Deployment.Configuration.RunningResources()
			record.ActiveRevision = model.ContainerRevision(record.Deployment)
			baselineMissing = true
		}
	}

	if err == nil && record.TransitionAt != 0 && r.now().UnixNano() >= record.TransitionAt {
		finishedAt := time.Unix(0, record.TransitionAt).Unix()
		if record.State == model.RuntimeStateStopping {
			record.State = model.RuntimeStateStopped
			record.StoppedAt = finishedAt
		} else {
			record.State = model.RuntimeStateRunning
			record.ActiveResources = record.Deployment.Configuration.RunningResources()
			record.AppliedDiskMB = new(record.Deployment.Configuration.DiskMB)
			record.ActiveRevision = model.ContainerRevision(record.Deployment)
			record.StartedAt, record.StoppedAt = finishedAt, 0
		}

		record.TransitionAt = 0
		record.logAction("completed")
		err = r.db.WithContext(ctx).Save(&record).Error
	} else if baselineMissing {
		err = r.db.WithContext(ctx).Save(&record).Error
	}

	return record, err
}

const lifecycleDuration = 5 * time.Second

func (record *runtimeRecord) logAction(phase string) {
	record.Logs += timestampLog(fmt.Sprintf("[Mock Spark] %s %s; state=%s\n", record.Operation, phase, record.State))
	if len(record.Logs) > 32000 {
		record.LogCursor = max(0, record.LogCursor-(len(record.Logs)-16000))
		record.Logs = record.Logs[len(record.Logs)-16000:]
	}
}

// Deploy durably records desired configuration, preserving the simulated runtime state.
func (r *Runtime) Deploy(ctx context.Context, spark string, deployment model.Deployment) (model.ConfigurationReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.checkConfigurationDelivery(ctx, spark); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	record, err := r.load(ctx, spark, deployment.ServerID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var existing runtimeRecord
		if lookup := r.db.WithContext(ctx).Where("server_id = ?", deployment.ServerID).Take(&existing).Error; lookup == nil {
			return r.stageDeployment(ctx, spark, deployment)
		} else if !errors.Is(lookup, gorm.ErrRecordNotFound) {
			return model.ConfigurationReceipt{}, lookup
		}

		record = newRecord(spark, deployment)
	} else if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	previousRules := record.Deployment.Ember.LogAlerts
	record.Deployment = deployment
	record.configureLogAlerts(previousRules)

	if err := r.db.WithContext(ctx).Save(&record).Error; err != nil {
		return model.ConfigurationReceipt{}, err
	}

	encoded, err := json.Marshal(deployment)
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	revision := sha256.Sum256(encoded)

	return model.ConfigurationReceipt{ServerID: deployment.ServerID, Revision: hex.EncodeToString(revision[:])}, nil
}

// Action simulates lifecycle commands and reports fresh, repeatable resource readings.
func (r *Runtime) Action(ctx context.Context, spark string, request model.RuntimeRequest) (model.RuntimeStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, err := r.load(ctx, spark, request.ServerID)
	if errors.Is(err, gorm.ErrRecordNotFound) && request.Action == model.ServerActionDelete {
		return model.RuntimeStatus{ServerID: request.ServerID, State: model.RuntimeStateDeleted}, nil
	}

	if errors.Is(err, gorm.ErrRecordNotFound) && (request.Action == model.ServerActionStatus || request.Action == model.ServerActionMetrics) {
		status := model.RuntimeStatus{ServerID: request.ServerID, State: model.RuntimeStateNotInstalled}
		if request.Action == model.ServerActionMetrics {
			status.Metrics = &model.ResourceUsage{ServerID: request.ServerID, State: model.RuntimeStateNotInstalled, ContainerError: "Deliver configuration before collecting usage.", DiskError: "Deliver configuration before collecting usage."}
		}

		return status, nil
	}

	if err != nil {
		return model.RuntimeStatus{}, err
	}

	readOnly := request.Action == model.ServerActionStatus || request.Action == model.ServerActionLogs || request.Action == model.ServerActionMetrics
	if record.TransitionAt != 0 && !readOnly && request.Action != model.ServerActionKill {
		return model.RuntimeStatus{}, service.ErrServerActive
	}

	switch request.Action {
	case model.ServerActionStatus, model.ServerActionLogs, model.ServerActionMetrics:
	case model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionReinstall:
		if request.Action == model.ServerActionInstall && record.State != model.RuntimeStateNotInstalled && record.State != model.RuntimeStateDeleted {
			return model.RuntimeStatus{}, errors.New("server is already installed")
		}

		if request.Action == model.ServerActionReinstall && request.Content == "clean" {
			record.Files = mockDeploymentFiles(record.Deployment)
		}

		if exceedsDiskLimit(record) {
			return model.RuntimeStatus{}, fileError(model.FileLimitExceeded, "Game data exceeds the saved disk allocation.")
		}

		if record.Deployment.Ember.Installer.IsSteamCMD() {
			record.SteamBuild = mockSteamPublicBuild
			record.StoppedAt = r.now().Unix()
			record.Logs += timestampLog("[Mock SteamCMD] Game files are at the simulated public build. No download performed.")
		}

		record.AppliedDiskMB = new(record.Deployment.Configuration.DiskMB)
		record.State = model.RuntimeStateStopped
	case model.ServerActionStart, model.ServerActionRestart:
		if record.State == model.RuntimeStateNotInstalled || record.State == model.RuntimeStateDeleted {
			return model.RuntimeStatus{}, errors.New("install the mock server before starting it")
		}

		if request.Action == model.ServerActionStart && record.State == model.RuntimeStateRunning {
			break
		}

		if exceedsDiskLimit(record) {
			return model.RuntimeStatus{}, fileError(model.FileLimitExceeded, "Game data exceeds the saved disk allocation.")
		}

		record.State = model.RuntimeStateStarting
		if request.Action == model.ServerActionRestart {
			record.State = model.RuntimeStateRestarting
		}

		record.TransitionAt = r.now().Add(lifecycleDuration).UnixNano()
	case model.ServerActionStop:
		if record.State == model.RuntimeStateRunning {
			record.State = model.RuntimeStateStopping
			record.TransitionAt = r.now().Add(lifecycleDuration).UnixNano()
		}
	case model.ServerActionKill:
		if record.State != model.RuntimeStateStopped {
			record.StoppedAt = r.now().Unix()
		}

		record.TransitionAt = 0
		record.State = model.RuntimeStateStopped
	case model.ServerActionBackup, model.ServerActionRestore:
		if err := r.backupAction(ctx, &record, request); err != nil {
			return model.RuntimeStatus{}, err
		}
	case model.ServerActionDelete:
		record.AppliedDiskMB = nil
		record.State = model.RuntimeStateDeleted
	case model.ServerActionCommand:
		if record.State != model.RuntimeStateRunning {
			return model.RuntimeStatus{}, errors.New("mock server is not running")
		}

		record.Logs += timestampLog(fmt.Sprintf("[Console] > %s\n[Mock server] Command received.\n", request.Content))
		if record.Deployment.Ember.Installer.IsSteamCMD() && strings.TrimSpace(request.Content) == "mock-steam outdated" {
			record.SteamBuild = mockSteamPublicBuild - 1
			record.Logs += timestampLog("[Mock SteamCMD] Simulated an older installed build on this server.")
		}

		if err := r.configurationCommand(ctx, record.SparkID, request.Content); err != nil {
			return model.RuntimeStatus{}, err
		}

		if err := r.gameCommand(ctx, record, request.Content); err != nil {
			return model.RuntimeStatus{}, err
		}
	default:
		return model.RuntimeStatus{}, fmt.Errorf("%s is not simulated in mock mode", request.Action)
	}

	if !readOnly {
		record.OperationID, record.Operation = request.OperationID, request.Action
		switch request.Action {
		case model.ServerActionStart, model.ServerActionRestart:
			record.beginLogExecution(model.LogRuntime, request.OperationID)
		case model.ServerActionInstall, model.ServerActionReinstall, model.ServerActionUpdate:
			record.beginLogExecution(model.LogInstallation, request.OperationID)
		}

		phase := "completed"
		if record.TransitionAt != 0 {
			phase = "in progress"
		}

		record.logAction(phase)

		if err := r.db.WithContext(ctx).Save(&record).Error; err != nil {
			return model.RuntimeStatus{}, err
		}

		if request.Action != model.ServerActionCommand && (request.Action != model.ServerActionBackup || request.BackupOptions.StopServer) {
			delete(r.gameSessions, record.ServerID)
		}
	}

	if record.matchLogAlerts() {
		if err := r.db.WithContext(ctx).Save(&record).Error; err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	status := model.RuntimeStatus{ServerID: record.ServerID, State: record.State, Ready: record.State == model.RuntimeStateRunning, Busy: record.TransitionAt != 0, FileSystemBusy: record.TransitionAt != 0 && record.Operation.LocksFileSystem(), OperationID: record.OperationID, Operation: record.Operation, DiskQuotaEnforced: quotaEnforced(record)}
	status.SteamCMD = record.Deployment.Ember.Installer.IsSteamCMD()

	status.GameUpdateAvailable = status.SteamCMD && record.State == model.RuntimeStateRunning && record.SteamBuild != 0 && record.SteamBuild != mockSteamPublicBuild
	if record.State == model.RuntimeStateRunning {
		status.ActiveRevision = record.ActiveRevision
	}

	status.ContainerAbsent = record.State == model.RuntimeStateNotInstalled || record.State == model.RuntimeStateDeleted
	if record.SparkID != "mock-america" || (record.State == model.RuntimeStateRunning && record.ActiveRevision == model.ContainerRevision(record.Deployment)) {
		status.VerifiedDiskMB = record.AppliedDiskMB
	}

	status.RestartRequired = record.State == model.RuntimeStateRunning && record.ActiveRevision != model.ContainerRevision(record.Deployment)

	if record.State == model.RuntimeStateRunning && record.ActiveResources != nil {
		active := *record.ActiveResources
		active.DiskMB = record.AppliedDiskMB
		status.RunningResources = &active
	}

	status.LogObservation = record.LogObservation
	if status.Busy {
		status.OperationState = model.OperationRunning
		status.Progress = "Mock server is " + string(record.State) + "."
	} else if record.OperationID != "" {
		status.OperationState = model.OperationSucceeded
		status.Progress = "Complete"
	}

	if record.SparkID == "mock-america" && record.Deployment.Configuration.DiskMB > 0 {
		status.DiskQuotaErrorCode = model.RuntimeQuotaUnavailable
		status.DiskQuotaError = "Hard disk quotas are unavailable on this mock Spark. Game-data usage is still monitored."
	}

	if request.Action == model.ServerActionLogs {
		status.Logs = record.Logs
	}

	if request.Action == model.ServerActionMetrics {
		status.Metrics = metrics(record)
	}

	return status, nil
}

func metrics(record runtimeRecord) *model.ResourceUsage {
	now := time.Now().Unix()
	cpu := 0.0
	memory := int64(0)
	disk := diskUsage(record)

	if record.State == model.RuntimeStateRunning {
		cpu = 35 + 15*math.Sin(float64(now%360)/12)
		memory = record.Deployment.Configuration.MemoryMB * (1 << 20) / 3
	}

	return &model.ResourceUsage{ServerID: record.ServerID, State: record.State, StartedAt: record.StartedAt, StoppedAt: record.StoppedAt, CPUPercent: &cpu, MemoryBytes: &memory, DiskBytes: &disk, SampledAt: now, DiskSampledAt: now, DiskQuotaEnforced: quotaEnforced(record)}
}

func quotaEnforced(record runtimeRecord) bool {
	return record.SparkID != "mock-america" && record.AppliedDiskMB != nil && *record.AppliedDiskMB > 0 && *record.AppliedDiskMB == record.Deployment.Configuration.DiskMB
}

func exceedsDiskLimit(record runtimeRecord) bool {
	mb := record.Deployment.Configuration.DiskMB
	return mb > 0 && diskUsage(record) > mb*(1<<20)
}

func diskUsage(record runtimeRecord) int64 {
	// Editing a quota must not change the size of the simulated game files.
	var size int64
	for _, data := range record.Files {
		size += int64(len(data))
	}

	return size
}

// Console streams saved output and subsequent command responses until the client disconnects.
func (r *Runtime) Console(ctx context.Context, spark, id string, emit func(model.ConsoleEvent) error) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	previous := ""
	connected := false

	for {
		status, err := r.Action(ctx, spark, model.RuntimeRequest{ServerID: id, Action: model.ServerActionLogs})
		if err != nil {
			return err
		}

		if !connected {
			if err := emit(model.ConsoleEvent{Ready: true}); err != nil {
				return err
			}

			connected = true
		}

		if status.Logs != previous {
			content := status.Logs
			if len(previous) <= len(content) && content[:len(previous)] == previous {
				content = content[len(previous):]
			}

			if err := emit(model.ConsoleEvent{Content: content}); err != nil {
				return err
			}

			previous = status.Logs
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
