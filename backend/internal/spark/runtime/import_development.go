//go:build !production

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

// RefreshDevelopmentImage makes a simulated registry change visible without
// waiting for the normal hourly check. No image is pulled.
func (m *Manager) RefreshDevelopmentImage(ctx context.Context, ref string) error {
	if strings.Contains(ref, "@") || dockerImageID.MatchString(ref) {
		return nil
	}

	ref = ImageKey(ref)

	version, err := m.registryImage(ctx, ref)
	if err != nil {
		return err
	}

	m.images.publish(ref, version, time.Now())

	return nil
}

// ImportedLogWindow maps the simulator's byte cursor to timestamps in the
// materialized runtime container. The fence belongs to that execution only.
type ImportedLogWindow struct {
	Process         ProcessState
	ObservedThrough time.Time
	Definition      model.RuntimeDefinition
	Ready           bool
}

// ExecutionID identifies the materialized process to both Spark and the panel.
func (w ImportedLogWindow) ExecutionID() string { return w.Process.executionID() }

// ImportState writes one recovered server into an offline staging directory.
// It deliberately does not construct a manager, start observers, or probe the host.
func ImportState(directory string, status model.RuntimeStatus, installed bool, revision string, window ImportedLogWindow) error {
	if !utils.IsValidResourceID(status.ServerID) {
		return errors.New("invalid imported server identity")
	}

	m := Manager{Directory: directory}

	data, err := EncodeImportedLogHistory(status.LogObservation, window)
	if err != nil {
		return err
	}

	if len(data) != 0 {
		if err := writeAtomic(filepath.Join(m.root(status.ServerID), "log-state.json"), data, 0600); err != nil {
			return err
		}
	}

	status.LogObservation = nil

	return m.persist(status.ServerID, &entry{
		Status: status, Installed: installed, Revision: revision, UpdateIncomplete: status.UpdateIncomplete,
		RunningResources: status.RunningResources, LastVerifiedQuotaMB: status.VerifiedDiskMB, AccountedDiskMB: status.VerifiedDiskMB,
	})
}

// EncodeImportedLogHistory prepares the monitor checkpoint for an offline or
// still-in-transit legacy execution. It never changes the source observation.
func EncodeImportedLogHistory(history *model.LogObservation, window ImportedLogWindow) ([]byte, error) {
	state := logMonitorState{Sources: map[model.LogPhase]*logSourceState{}}

	if history != nil {
		if err := history.Validate(); err != nil {
			return nil, err
		}

		state.Alerts = history.Alerts
		state.ImportedInstallerExecution = history.Executions[model.LogInstallation]
	}

	if execution := window.Process.executionID(); execution != "" {
		through := make(map[string]time.Time)

		for _, rule := range window.Definition.LogAlerts {
			if !window.ObservedThrough.IsZero() && (rule.Phase == "" || rule.Phase == model.LogRuntime) {
				through[rule.Key()] = window.ObservedThrough
			}
		}
		// Keep occurrence IDs stable for acknowledgements. Only detections
		// belonging to the materialized execution receive its new identity.
		cloned := false

		for i, alert := range state.Alerts {
			if alert.Phase == model.LogRuntime && alert.ExecutionID == history.Executions[model.LogRuntime] && alert.ExecutionID != execution {
				if !cloned {
					state.Alerts = slices.Clone(state.Alerts)
					cloned = true
				}

				state.Alerts[i].ExecutionID = execution
			}
		}

		state.ReadinessKey = readinessKey(window.Definition)
		state.Sources[model.LogRuntime] = &logSourceState{ContainerID: window.Process.ID, StartedAt: window.Process.StartedAt, Cursor: window.Process.StartedAt, ExecutionID: execution, ImportedThrough: through, Ready: window.Ready}
	}

	if len(state.Sources) != 0 || len(state.Alerts) != 0 || state.ImportedInstallerExecution != "" {
		return json.Marshal(state)
	}

	return nil, nil
}

// ImportJobCheckpoint writes the fence alongside its migrated immutable archive.
func ImportJobCheckpoint(directory string, result model.JobResult, role model.JobRole, format, name string, attempt int64, installed bool) error {
	if !utils.IsValidResourceID(result.ID) || !utils.IsValidResourceID(result.ServerID) || (role != model.JobSource && role != model.JobTarget) || attempt < 0 {
		return errors.New("invalid imported transfer identity")
	}

	if (format != "" && format != "backup") || (name != "" && !model.BackupName(name)) {
		return errors.New("invalid imported transfer archive")
	}

	m := Manager{Directory: directory}
	result.Data = nil // read responses, never durable checkpoint data

	return m.saveTransfer(&localTransfer{JobResult: result, Role: role, ArchiveFormat: format, ArchiveName: name, Attempt: attempt, Installed: installed})
}

// EncodeTransfer uses Spark's archive format and limits to convert an offline
// snapshot. The scratch trees are readable by the importer; dataModes restores
// the original permissions of game-data entries without restricting traversal.
func EncodeTransfer(ctx context.Context, output io.Writer, directory string, d model.Deployment, id string, installed bool, dataModes map[string]uint32) error {
	return encodeTransfer(ctx, &transferWriter{Writer: output}, directory, d, id, installed, dataModes)
}
