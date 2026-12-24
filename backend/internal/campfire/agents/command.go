package agents

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"

	"campfire/internal/campfire/agents/rpc"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// ErrDisconnected means the assigned Spark has no usable authenticated session.
var ErrDisconnected = errors.New("spark disconnected")

// ErrDisconnectedBeforeSend guarantees the command never entered Spark's outbound queue.
// ErrDisconnected alone can also mean the acknowledgement was lost.
var ErrDisconnectedBeforeSend = fmt.Errorf("%w before dispatch", ErrDisconnected)

// PruneSpark requests bounded cleanup of unused Campfire Docker resources.
func (h *Hub) PruneSpark(ctx context.Context, id string) (model.PruneResult, error) {
	response, err := h.Execute(ctx, id, protocol.Command{Name: protocol.PruneSpark})
	return rpc.Prune(response, err)
}

// UpdateSpark requests a verified client replacement; reconnection confirms the running version.
func (h *Hub) UpdateSpark(ctx context.Context, id, version string) error {
	response, err := h.Execute(ctx, id, protocol.Command{Name: protocol.UpdateSpark, SparkVersion: version})
	return rpc.Update(response, err, version)
}

// ReinstallSpark waits for the replaced process to disconnect before acknowledging.
func (h *Hub) ReinstallSpark(ctx context.Context, id, version string) error {
	ctx, cancel := context.WithTimeout(ctx, protocol.SparkUpdateTimeout)
	defer cancel()

	h.mu.RLock()
	current := h.peers[id]
	h.mu.RUnlock()

	if current == nil {
		return ErrDisconnected
	}

	response, err := h.execute(ctx, id, protocol.Command{Name: protocol.ReinstallSpark, SparkVersion: version}, current)
	if err := rpc.Reinstall(response, err, version); err != nil {
		return err
	}

	select {
	case <-current.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Job dispatches one bounded archive operation to an authenticated Spark.
func (h *Hub) Job(ctx context.Context, id string, request model.JobRequest) (model.JobResult, error) {
	response, err := h.Execute(ctx, id, protocol.Command{Name: protocol.ServerJob, Job: &request})
	return rpc.Job(response, err, request.ID, request.ServerID)
}

// Files dispatches file management over the existing authenticated agent session.
func (h *Hub) Files(ctx context.Context, id string, request model.FileRequest) (model.FileResult, error) {
	response, err := h.Execute(ctx, id, protocol.Command{Name: protocol.ServerFiles, Files: &request})
	return rpc.Files(response, err, request.ServerID)
}

// Action dispatches a typed lifecycle request to the assigned remote Spark.
func (h *Hub) Action(ctx context.Context, id string, request model.RuntimeRequest) (model.RuntimeStatus, error) {
	response, err := h.Execute(ctx, id, protocol.Command{Name: protocol.ServerAction, Runtime: &request})
	return rpc.Status(response, err, request.ServerID)
}

// Execute waits for a matching response within the command's bounded time budget.
func (h *Hub) Execute(ctx context.Context, id string, command protocol.Command) (protocol.CommandResponse, error) {
	return h.execute(ctx, id, command, nil)
}

func (h *Hub) execute(ctx context.Context, id string, command protocol.Command, expected *peer) (protocol.CommandResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, protocol.CommandTimeout(command))
	defer cancel()

	command.ID = rand.Text()
	command.Deadline, _ = ctx.Deadline()

	h.mu.RLock()
	current := h.peers[id]
	h.mu.RUnlock()

	if current == nil || (expected != nil && current != expected) {
		return protocol.CommandResponse{}, ErrDisconnectedBeforeSend
	}

	if err := protocol.RequireCommand(current.info.Capabilities, command); err != nil {
		return protocol.CommandResponse{}, err
	}

	message := protocol.Message{Type: protocol.MessageTypeCommand, Protocol: current.info.Protocol, Command: &command}

	encoded, err := json.Marshal(message)
	if err != nil || len(encoded) > 2<<20 {
		return protocol.CommandResponse{}, errors.New("command exceeds protocol limits")
	}

	response := make(chan protocol.CommandResponse, 1)

	current.mu.Lock()
	if len(current.pending) >= 64 {
		current.mu.Unlock()
		return protocol.CommandResponse{}, errors.New("spark command queue is full")
	}

	current.pending[command.ID] = response

	current.mu.Unlock()
	defer func() {
		current.mu.Lock()
		delete(current.pending, command.ID)
		current.mu.Unlock()
	}()

	select {
	case current.outbound <- message:
	case <-current.done:
		return protocol.CommandResponse{}, ErrDisconnectedBeforeSend
	case <-ctx.Done():
		return protocol.CommandResponse{}, ctx.Err()
	}

	var result protocol.CommandResponse
	select {
	case result = <-response:
	case <-current.done:
		// A restarting Spark can disconnect immediately after its acknowledgement.
		select {
		case result = <-response:
		default:
			return protocol.CommandResponse{}, ErrDisconnected
		}
	case <-ctx.Done():
		return protocol.CommandResponse{}, ctx.Err()
	}

	if result.Error != nil {
		return result, result.Error
	}

	return result, nil
}

// Deploy delivers a configuration and requires an acknowledgement for that server.
func (h *Hub) Deploy(ctx context.Context, id string, deployment model.Deployment) (model.ConfigurationReceipt, error) {
	result, err := h.Execute(ctx, id, protocol.Command{Name: protocol.ConfigureServer, Deployment: &deployment})
	return rpc.Receipt(result, err, deployment.ServerID)
}
