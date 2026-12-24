package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// ObservationHost reads container state and timestamped console output without
// changing the process. Inspection and logs accept a name or an immutable ID.
type ObservationHost interface {
	ContainerLogs(context.Context, string, LogWindow) (string, error)
	InspectProcess(context.Context, string) (ProcessState, error)
	// ContainerExists matches the exact name, including stopped containers.
	ContainerExists(context.Context, string) (bool, error)
}

// LogWindow selects timestamped lines within inclusive time bounds. A zero
// time is unbounded; a zero tail returns all selected lines.
type LogWindow struct {
	Since, Until time.Time
	Tail         uint
}

// ProcessState identifies the current container execution. Crash cause is
// established from events, not Docker's sticky OOMKilled flag.
type ProcessState struct {
	ID, Status            string
	Running               bool
	StartedAt, FinishedAt time.Time
}

func stoppedContainer(state string) bool {
	return state == "exited" || state == "created"
}

func stoppedOrMissing(state string) bool {
	return state == "missing" || stoppedContainer(state)
}

// A dead container confirms inactivity for rollback, but not a clean stop
// for maintenance or power operations.
func inactiveContainer(state string) bool {
	return stoppedContainer(state) || state == "dead"
}

func inactiveOrMissing(state string) bool {
	return state == "missing" || inactiveContainer(state)
}

// For observations, an absent process is a known state, not a transport failure.
func observeProcess(ctx context.Context, host ObservationHost, key string) (ProcessState, error) {
	state, err := host.InspectProcess(ctx, key)
	if errors.Is(err, ErrContainerNotFound) {
		return ProcessState{Status: "missing"}, nil
	}

	return state, err
}

func (h dockerHost) ContainerLogs(ctx context.Context, key string, window LogWindow) (string, error) {
	args := []string{"logs", "--timestamps"}
	if window.Tail > 0 {
		args = append(args, "--tail", strconv.FormatUint(uint64(window.Tail), 10))
	}

	if !window.Until.IsZero() {
		args = append(args, "--until", window.Until.UTC().Format(time.RFC3339Nano))
	}

	if !window.Since.IsZero() {
		args = append(args, "--since", window.Since.UTC().Format(time.RFC3339Nano))
	}

	output, err := h.Run(ctx, nil, append(args, key)...)
	if err != nil {
		return "", classifyContainerError(output, err)
	}

	return output, nil
}

const inspectProcessFormat = `{"ID":{{json .Id}},"Status":{{json .State.Status}},"Running":{{json .State.Running}},"StartedAt":{{json .State.StartedAt}},"FinishedAt":{{json .State.FinishedAt}}}`

func (h dockerHost) InspectProcess(ctx context.Context, key string) (ProcessState, error) {
	output, err := h.Run(ctx, nil, "inspect", "--format", inspectProcessFormat, key)
	if err != nil {
		return ProcessState{}, classifyContainerError(output, err)
	}

	var state ProcessState

	err = json.Unmarshal([]byte(output), &state)

	return state, err
}

func (h dockerHost) ContainerExists(ctx context.Context, name string) (bool, error) {
	output, err := h.Run(ctx, nil, "ps", "--all", "--filter", "name=^/"+name+"$", "--format", "{{.ID}}")
	return err == nil && strings.TrimSpace(output) != "", err
}
