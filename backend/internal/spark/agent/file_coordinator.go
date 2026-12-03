package agent

import (
	"sync"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// Store-wide admission survives reconnects. Fence the same server before a
// command can wait on its runtime lock in the socket reader. Cache waiters do
// not consume the foreground read-scan budget.
type fileCoordinator struct {
	mu                  sync.Mutex
	exclusive           map[string]bool
	scans, measurements int
}

func (w *fileCoordinator) admit(cmd protocol.Command) (func(), *protocol.CommandError) {
	w.mu.Lock()
	defer w.mu.Unlock()

	var server string

	plan := model.FileInline
	busy := func() *protocol.CommandError {
		return &protocol.CommandError{Code: protocol.CommandErrorCode(model.FileBusy), Message: "Wait for the current file operation to finish."}
	}

	switch cmd.Name {
	case protocol.ServerFiles:
		if cmd.Files == nil {
			return nil, unsupportedFiles()
		}

		server = cmd.Files.ServerID
		plan = cmd.Files.Execution()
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
		if len(w.exclusive) != 0 {
			return nil, busy()
		}
	}

	if w.exclusive[server] {
		return nil, busy()
	}

	switch plan {
	case model.FileInline, model.FileSession:
		return nil, nil
	case model.FileReadScan, model.FileMeasurement:
		count, limit := &w.scans, 4
		if plan == model.FileMeasurement {
			count, limit = &w.measurements, 32
		}

		if *count >= limit {
			return nil, &protocol.CommandError{Code: protocol.CommandErrorCode(model.FileBusy), Message: "File scan capacity reached. Try again shortly."}
		}

		*count++

		return func() { w.mu.Lock(); *count--; w.mu.Unlock() }, nil
	case model.FileExclusiveWorker, model.FileStagedBuild:
		if len(w.exclusive) >= 4 {
			return nil, busy()
		}

		if w.exclusive == nil {
			w.exclusive = make(map[string]bool)
		}

		w.exclusive[server] = true

		return func() { w.mu.Lock(); delete(w.exclusive, server); w.mu.Unlock() }, nil
	default:
		return nil, unsupportedFiles()
	}
}

func unsupportedFiles() *protocol.CommandError {
	return &protocol.CommandError{Code: protocol.CommandErrorCode(model.FileInvalid), Message: "Unsupported file operation."}
}
