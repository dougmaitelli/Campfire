package agent

import (
	"sync"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// The runtime holds the server's entry lock throughout copy and recursive chmod. Reject
// conflicting commands before the socket reader can block on that lock. Keep
// admission across reconnects until the worker actually leaves the filesystem.
type fileWalks struct {
	mu     sync.Mutex
	active map[string]bool
}

// admit returns a release function only for a newly reserved worker.
func (w *fileWalks) admit(cmd protocol.Command) (release func(), ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	var (
		server string
		walk   bool
	)

	switch cmd.Name {
	case protocol.ServerFiles:
		if cmd.Files != nil {
			server = cmd.Files.ServerID
			walk = cmd.Files.Operation == model.FileOperationCopy || cmd.Files.Operation == model.FileOperationChmod && cmd.Files.Recursive
		}
	case protocol.ServerAction:
		if cmd.Runtime != nil {
			server = cmd.Runtime.ServerID
		}
	case protocol.ConfigureServer:
		if cmd.Deployment != nil {
			server = cmd.Deployment.ServerID
		}
	case protocol.ServerJob:
		if cmd.Job != nil {
			server = cmd.Job.ServerID
		}
	case protocol.UpdateSpark, protocol.ReinstallSpark, protocol.PruneSpark:
		return nil, len(w.active) == 0
	}

	if w.active[server] {
		return nil, false
	}

	if !walk {
		return nil, true
	}

	const maxWalks = 4
	if len(w.active) >= maxWalks {
		return nil, false
	}

	if w.active == nil {
		w.active = make(map[string]bool)
	}

	w.active[server] = true

	return func() { w.mu.Lock(); delete(w.active, server); w.mu.Unlock() }, true
}
