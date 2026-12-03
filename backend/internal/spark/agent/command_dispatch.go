package agent

import (
	"context"
	"sync"

	"campfire/internal/shared/protocol"
)

// commandDispatch owns a connection's command execution and replies. Admission
// lives on the store so an exclusive worker stays fenced across reconnects.
type commandDispatch struct {
	store   *ConfigurationStore
	execute func(protocol.Command) protocol.CommandResponse
	send    func(protocol.Message) error
	scans   sync.WaitGroup
}

// dispatch returns an inline reply, or nil when a worker will send its own.
func (d *commandDispatch) dispatch(ctx context.Context, cancel context.CancelFunc, cmd protocol.Command) *protocol.CommandResponse {
	release, refusal := d.store.fileCoordinator.admit(cmd)
	if refusal != nil {
		return &protocol.CommandResponse{ID: cmd.ID, Error: refusal}
	}

	if release != nil {
		work := func() { reply := d.execute(cmd); release(); d.reply(ctx, cancel, reply) }
		if cmd.Files.Operation.IsReadScan() {
			d.scans.Go(work)
		} else {
			go work()
		}

		return nil
	}

	switch cmd.Name {
	case protocol.DiagnoseSpark:
		if !d.store.diagnosticSlot.TryLock() {
			return &protocol.CommandResponse{ID: cmd.ID, Error: &protocol.CommandError{Code: protocol.ErrorRuntimeRejected, Message: "Host sample already in progress"}}
		}
		// A stuck filesystem probe must not hold up reconnect. Its store-wide slot
		// remains reserved until the worker actually finishes.
		go func() { defer d.store.diagnosticSlot.Unlock(); d.reply(ctx, cancel, d.execute(cmd)) }()

		return nil
	case protocol.UpdateSpark, protocol.ReinstallSpark, protocol.PruneSpark:
		response := updateWithHeartbeats(ctx, func() protocol.CommandResponse { return d.execute(cmd) }, d.send)
		return &response
	default:
		response := d.execute(cmd)
		return &response
	}
}

func (d *commandDispatch) reply(ctx context.Context, cancel context.CancelFunc, reply protocol.CommandResponse) {
	if ctx.Err() == nil {
		if err := d.send(protocol.Message{Type: protocol.MessageTypeResponse, Response: &reply}); err != nil {
			cancel()
		}
	}
}
