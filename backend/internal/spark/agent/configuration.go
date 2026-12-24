package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/shared/utils"
)

type logMonitorRuntime interface{ WatchLogs(model.Deployment) error }
type crashMonitorRuntime interface {
	WatchCrashes(model.Deployment) error
	SupportsCrashMonitoring() bool
}

func (s *ConfigurationStore) watchRuntime(deployment model.Deployment) error {
	if monitor, ok := s.Runtime.(logMonitorRuntime); ok {
		if err := monitor.WatchLogs(deployment); err != nil {
			return err
		}
	}

	if monitor, ok := s.Runtime.(crashMonitorRuntime); ok {
		return monitor.WatchCrashes(deployment)
	}

	return nil
}

// ConfigurationStore stores desired state on standalone Spark agents.
type ConfigurationStore struct {
	fileCoordinator    fileCoordinator
	Update             func(context.Context, string, bool) (string, error)
	RestartExecutable  string
	diagnosticSlot     sync.Mutex // One host probe across sessions, even if statfs stalls.
	sampleHost         func(string) *model.SparkDiagnostics
	NegotiatedProtocol int
	Directory          string
	mu                 sync.Mutex
	games              *gameIntegrations
	Runtime            interface {
		Execute(context.Context, model.Deployment, model.RuntimeRequest) (model.RuntimeStatus, error)
		Files(context.Context, model.Deployment, model.FileRequest) (model.FileResult, error)
	}
}

func (s *ConfigurationStore) capabilities() []string {
	offered := protocol.SupportedCapabilities()
	if rt, ok := s.Runtime.(interface{ SupportsSteamCMD() bool }); !ok || !rt.SupportsSteamCMD() {
		offered = slices.DeleteFunc(offered, func(c string) bool {
			return c == protocol.CapabilitySteamCMD
		})
	}

	if s.Runtime == nil {
		offered = slices.DeleteFunc(offered, func(c string) bool {
			return c == protocol.CapabilityFiles
		})
	}

	if _, ok := s.Runtime.(jobRuntime); !ok {
		offered = slices.DeleteFunc(offered, func(c string) bool { return c == protocol.CapabilityJobs })
	}

	if rt, ok := s.Runtime.(interface{ SupportsBackupDownload() bool }); !ok || !rt.SupportsBackupDownload() {
		offered = slices.DeleteFunc(offered, func(c string) bool { return c == protocol.CapabilityBackupRemote })
	}

	if monitor, ok := s.Runtime.(crashMonitorRuntime); !ok || !monitor.SupportsCrashMonitoring() {
		offered = slices.DeleteFunc(offered, func(capability string) bool { return capability == protocol.CapabilityCrashRecords })
	}

	if runtime, ok := s.Runtime.(interface{ SupportsLogMonitoring() bool }); !ok || !runtime.SupportsLogMonitoring() {
		offered = slices.DeleteFunc(offered, func(capability string) bool { return capability == protocol.CapabilityLogAlerts })
	}

	if s.games == nil {
		offered = slices.DeleteFunc(offered, func(capability string) bool {
			return capability == protocol.CapabilityGameIntegration
		})
	}

	if host, ok := s.Runtime.(interface{ DiskQuotaSupported() bool }); !ok || !host.DiskQuotaSupported() {
		offered = slices.DeleteFunc(offered, func(capability string) bool { return capability == protocol.CapabilityDiskQuota })
	}

	if s.Update == nil {
		offered = slices.DeleteFunc(offered, func(capability string) bool {
			return capability == protocol.CapabilitySelfUpdate
		})
	}

	if _, ok := s.Runtime.(interface {
		Prune(context.Context) (model.PruneResult, error)
	}); !ok {
		offered = slices.DeleteFunc(offered, func(capability string) bool { return capability == protocol.CapabilityPrune })
	}

	return offered
}

// Files resolves the saved game definition and invokes the shared file manager.
func (s *ConfigurationStore) Files(ctx context.Context, id string, request model.FileRequest) (model.FileResult, error) {
	deployment, err := s.savedDeployment(id, request.ServerID)
	if errors.Is(err, errInvalidServerIdentity) {
		return model.FileResult{}, &model.FileError{Code: model.FileInvalid, Message: "Invalid server identity."}
	}

	// Archive custody outlives game configuration. Only the authenticated panel
	// may address these immutable backup operations, never arbitrary game files.
	if errors.Is(err, errDeploymentMissing) {
		if s.Runtime != nil && (request.Operation == model.FileOperationBackupList || request.Operation == model.FileOperationBackupRead || request.Operation == model.FileOperationBackupDelete) {
			return s.Runtime.Files(ctx, model.Deployment{ServerID: request.ServerID}, request)
		}

		return model.FileResult{}, &model.FileError{Code: model.FileNotFound, Message: "Install the server before managing its files."}
	}

	if errors.Is(err, errDeploymentUnreadable) {
		return model.FileResult{}, model.FileProblem(model.FileIO, err)
	}

	if errors.Is(err, errDeploymentPlacement) {
		return model.FileResult{}, err
	}

	if err != nil {
		return model.FileResult{}, errors.New("invalid stored configuration")
	}

	if s.Runtime == nil {
		return model.FileResult{}, errors.New("file runtime unavailable")
	}

	if request.Operation == model.FileOperationCopy || request.Operation == model.FileOperationDiskUsage || (request.Operation == model.FileOperationChmod && request.Recursive) {
		probe, ok := s.Runtime.(interface{ SupportsRecursivePermissions() bool })
		if !ok || !probe.SupportsRecursivePermissions() {
			return model.FileResult{}, &model.FileError{Code: model.FileUnsupportedCapability, Message: "Safe directory traversal is unavailable on this Spark."}
		}
	}

	return s.Runtime.Files(ctx, deployment, request)
}

// Action loads the locally saved definition and invokes the shared runtime.
func (s *ConfigurationStore) Action(ctx context.Context, id string, request model.RuntimeRequest) (model.RuntimeStatus, error) {
	return s.action(ctx, id, request, s.capabilities())
}

func (s *ConfigurationStore) action(ctx context.Context, id string, request model.RuntimeRequest, capabilities []string) (model.RuntimeStatus, error) {
	deployment, err := s.savedDeployment(id, request.ServerID)
	if errors.Is(err, errDeploymentMissing) && (request.Action == model.ServerActionStatus || request.Action == model.ServerActionDelete) {
		checker, ok := s.Runtime.(interface {
			ConfirmServerAbsent(context.Context, string) error
		})
		if !ok {
			return model.RuntimeStatus{}, errors.New("cannot confirm server is absent without saved configuration")
		}

		if err := checker.ConfirmServerAbsent(ctx, request.ServerID); err != nil {
			return model.RuntimeStatus{}, err
		}

		if request.Action == model.ServerActionStatus {
			return model.RuntimeStatus{ServerID: request.ServerID, State: model.RuntimeStateNotInstalled, ContainerAbsent: true, VerifiedDiskMB: new(int64)}, nil
		}

		return model.RuntimeStatus{ServerID: request.ServerID, State: model.RuntimeStateDeleted}, nil
	}

	if errors.Is(err, errDeploymentMissing) && request.Action == model.ServerActionMetrics {
		return model.RuntimeStatus{ServerID: request.ServerID, State: model.RuntimeStateNotInstalled, Metrics: &model.ResourceUsage{ServerID: request.ServerID, State: model.RuntimeStateNotInstalled, ContainerError: "Deliver configuration before collecting usage.", DiskError: "Deliver configuration before collecting usage."}}, nil
	}

	if err != nil {
		return model.RuntimeStatus{}, err
	}

	if deployment.Ember.Installer.IsSteamCMD() && (request.Action == model.ServerActionInstall || request.Action == model.ServerActionUpdate || request.Action == model.ServerActionReinstall) {
		if err := protocol.Require(capabilities, protocol.InstallerCapabilities(deployment.Ember.Installer)...); err != nil {
			return model.RuntimeStatus{}, err
		}
	}

	if s.Runtime == nil {
		return model.RuntimeStatus{}, errors.New("docker runtime is not enabled")
	}

	return s.Runtime.Execute(ctx, deployment, request)
}

// Deploy validates placement and atomically persists execution instructions.
func (s *ConfigurationStore) Deploy(ctx context.Context, id string, deployment model.Deployment) (model.ConfigurationReceipt, error) {
	if err := ctx.Err(); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if s.Directory == "" || !utils.IsValidResourceID(deployment.ServerID) || !utils.IsValidResourceID(id) || deployment.Configuration.SparkID != id {
		return model.ConfigurationReceipt{}, errors.New("invalid configuration identity or placement")
	}

	if err := deployment.Validate(); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	data, err := json.Marshal(deployment)
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if len(data) > 1<<20 {
		return model.ConfigurationReceipt{}, errors.New("configuration exceeds storage limits")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	filename := filepath.Join(s.Directory, id, deployment.ServerID+".json")
	if previous, err := os.ReadFile(filename); err == nil && string(previous) != string(data) && s.Runtime != nil {
		if baseline, ok := s.Runtime.(interface {
			RememberContainerConfiguration(model.Deployment) error
		}); ok {
			old, err := decodePlacedDeployment(previous, id, deployment.ServerID)
			if err != nil {
				return model.ConfigurationReceipt{}, err
			}

			if err := baseline.RememberContainerConfiguration(old); err != nil {
				return model.ConfigurationReceipt{}, err
			}
		}
	}

	if err := agentidentity.WritePrivate(filename, data); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if s.games != nil && !deployment.Configuration.GameIntegration {
		s.games.unmount(deployment.ServerID)
	}

	if err := s.watchRuntime(deployment); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	return model.ConfigurationReceipt{ServerID: deployment.ServerID, Revision: agentidentity.Fingerprint(data)}, nil
}

// RestoreRuntimeMonitors reattaches observers to containers surviving a Spark restart.
func (s *ConfigurationStore) RestoreRuntimeMonitors(id string) error {
	if !utils.IsValidResourceID(id) {
		return errInvalidServerIdentity
	}

	entries, err := os.ReadDir(filepath.Join(s.Directory, id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		deployment, err := s.savedDeployment(id, strings.TrimSuffix(entry.Name(), ".json"))
		if errors.Is(err, errDeploymentMissing) || errors.Is(err, errDeploymentUnreadable) {
			return err
		}

		if err != nil {
			return errors.New("invalid saved monitoring placement")
		}

		if images, ok := s.Runtime.(interface{ RestoreRuntimeImage(model.Deployment) error }); ok {
			if err := images.RestoreRuntimeImage(deployment); err != nil {
				// Spark fences the unresolved selection and retries on access.
				// Do not take unrelated servers offline for a local failure.
				slog.Warn("Runtime image recovery pending", "server", deployment.ServerID, "error", err)

				if watchErr := s.watchRuntime(deployment); watchErr != nil {
					slog.Warn("Runtime monitoring unavailable during recovery", "server", deployment.ServerID, "error", watchErr)
				}

				continue
			}
		}

		if err := s.watchRuntime(deployment); err != nil {
			return err
		}
	}

	return nil
}

func (s *ConfigurationStore) executeNegotiated(ctx context.Context, id string, command protocol.Command, capabilities []string) protocol.CommandResponse {
	if err := protocol.RequireCommand(capabilities, command); err != nil {
		var failure *protocol.CommandError
		if errors.As(err, &failure) {
			return protocol.CommandResponse{ID: command.ID, Error: failure}
		}
	}

	return s.execute(ctx, id, command, capabilities)
}

func (s *ConfigurationStore) execute(ctx context.Context, id string, command protocol.Command, capabilities []string) protocol.CommandResponse {
	result := protocol.CommandResponse{ID: command.ID}
	// This fixed, read-only probe also diagnoses clocks too far apart to validate
	// ordinary command deadlines. It does not run any caller-supplied operation.
	if command.Name == protocol.DiagnoseSpark && command.ID != "" && len(command.ID) <= 128 && !command.Deadline.IsZero() {
		sample := s.sampleHost
		if sample == nil {
			sample = readDiagnostics
		}

		result.Diagnostics = sample(s.Directory)

		return result
	}

	if command.ID == "" || len(command.ID) > 128 || command.Deadline.IsZero() || !command.Deadline.After(time.Now()) || command.Deadline.After(time.Now().Add(protocol.CommandTimeout(command)+time.Second)) {
		result.Error = &protocol.CommandError{Code: protocol.ErrorInvalidDeadline, Message: "command deadline is invalid or expired"}
		return result
	}

	if command.Name == protocol.PruneSpark {
		pruner, ok := s.Runtime.(interface {
			Prune(context.Context) (model.PruneResult, error)
		})
		if !ok {
			result.Error = &protocol.CommandError{Code: protocol.ErrorUnsupportedCapability, Message: "Docker cleanup is unavailable on this node."}
			return result
		}

		ctx, cancel := context.WithDeadline(ctx, command.Deadline)
		defer cancel()

		pruned, err := pruner.Prune(ctx)
		if err != nil {
			result.Error = &protocol.CommandError{Code: protocol.ErrorPruneFailed, Message: err.Error()}
		} else {
			result.Prune = &pruned
		}

		return result
	}

	if command.Name == protocol.UpdateSpark || command.Name == protocol.ReinstallSpark {
		if s.Update == nil {
			result.Error = &protocol.CommandError{Code: protocol.ErrorUnsupportedCapability, Message: "Restart Spark without an enrollment token before using remote updates."}
			return result
		}

		ctx, cancel := context.WithDeadline(ctx, command.Deadline)
		defer cancel()

		filename, err := s.Update(ctx, command.SparkVersion, command.Name == protocol.ReinstallSpark)
		if err != nil {
			result.Error = &protocol.CommandError{Code: protocol.ErrorUpdateFailed, Message: fmt.Sprintf("%.1024s", err.Error())}
			return result
		}

		s.RestartExecutable = filename
		result.SparkVersion = command.SparkVersion

		return result
	}

	if command.Name == protocol.ServerJob {
		ctx, cancel := context.WithDeadline(ctx, command.Deadline)
		defer cancel()

		if command.Job == nil {
			result.Error = &protocol.CommandError{Code: protocol.ErrorInvalidJob, Message: "Job request required."}
			return result
		}

		transfer, err := s.Job(ctx, id, *command.Job)
		if err != nil {
			result.Error = &protocol.CommandError{Code: protocol.ErrorJobFailed, Message: fmt.Sprintf("%.1024s", err.Error())}
		} else {
			result.Job = &transfer
		}

		return result
	}

	if command.Name == protocol.ServerFiles {
		if command.Files == nil {
			result.Error = &protocol.CommandError{Code: protocol.CommandErrorCode(model.FileInvalid), Message: "File request required."}
			return result
		}

		ctx, cancel := context.WithDeadline(ctx, command.Deadline)
		defer cancel()

		files, err := s.Files(ctx, id, *command.Files)
		if err != nil {
			var failure *model.FileError
			if errors.As(err, &failure) {
				result.Error = &protocol.CommandError{Code: protocol.CommandErrorCode(failure.Code), Message: failure.Message}
			} else {
				result.Error = &protocol.CommandError{Code: protocol.CommandErrorCode(model.FileIO), Message: "File operation unavailable."}
			}

			return result
		}

		result.Files = &files

		return result
	}

	if command.Name == protocol.ServerAction {
		if command.Runtime == nil {
			result.Error = &protocol.CommandError{Code: protocol.ErrorInvalidOperation, Message: "runtime request is required"}
			return result
		}

		ctx, cancel := context.WithDeadline(ctx, command.Deadline)
		defer cancel()

		ctx, timeout := context.WithTimeout(ctx, 5*time.Second)
		defer timeout()

		status, err := s.action(ctx, id, *command.Runtime, capabilities)
		if err != nil {
			result.Error = &protocol.CommandError{Code: protocol.ErrorRuntimeRejected, Message: err.Error()}
			return result
		}

		result.Status = &status

		return result
	}

	if command.Name != protocol.ConfigureServer {
		result.Error = &protocol.CommandError{Code: protocol.ErrorUnsupportedCommand, Message: "unsupported agent operation"}
		return result
	}

	if command.Deployment == nil {
		result.Error = &protocol.CommandError{Code: protocol.ErrorInvalidConfiguration, Message: "configuration is required"}
		return result
	}

	ctx, cancel := context.WithDeadline(ctx, command.Deadline)
	defer cancel()

	receipt, err := s.Deploy(ctx, id, *command.Deployment)
	if err != nil {
		// Configuration may contain secrets; never return storage paths or raw payloads.
		result.Error = &protocol.CommandError{Code: protocol.ErrorConfigurationRejected, Message: "could not validate or persist configuration"}
		return result
	}

	result.Receipt = &receipt

	return result
}
