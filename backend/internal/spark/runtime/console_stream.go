package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"
	"unicode/utf8"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

const consoleContainerPollInterval = 250 * time.Millisecond
const consoleInspectTimeout = 3 * time.Second
const consolePreloadLines = 1000

// Follow relays Docker's demultiplexed stdout and stderr with bounded chunks.
func (Docker) Follow(ctx context.Context, name string, emit func(string) error) error {
	command, err := dockerCommand(ctx, "logs", "--timestamps", "--follow", "--tail", strconv.Itoa(consolePreloadLines), name)
	if err != nil {
		return err
	}

	return followCommand(ctx, command, emit)
}

func followCommand(ctx context.Context, command *exec.Cmd, emit func(string) error) error {
	reader, writer := io.Pipe()
	command.Stdout = writer

	command.Stderr = writer
	if err := command.Start(); err != nil {
		_ = reader.Close()
		_ = writer.Close()

		return errors.New("Docker console unavailable")
	}

	done := make(chan error, 1)

	go func() { err := command.Wait(); _ = writer.CloseWithError(err); done <- err }()

	stop := context.AfterFunc(ctx, func() { _ = reader.CloseWithError(ctx.Err()) })
	defer stop()
	defer func() { _ = reader.Close() }()

	buffer := make([]byte, 8192)
	pending := []byte{}

	var result error

	for {
		n, err := reader.Read(buffer)
		pending = append(pending, buffer[:n]...)

		end := len(pending)
		if err == nil {
			for end > 0 && !utf8.Valid(pending[:end]) && len(pending)-end < utf8.UTFMax {
				end--
			}
		}

		if end > 0 {
			if emitErr := emit(string(pending[:end])); emitErr != nil {
				result = emitErr
				break
			}

			pending = append(pending[:0], pending[end:]...)
		}

		if err != nil {
			if !errors.Is(err, io.EOF) {
				result = errors.New("Docker console interrupted")
			}

			break
		}
	}

	if result != nil {
		_ = command.Process.Kill()
		_ = reader.Close()
	}

	if err := <-done; err != nil && result == nil {
		result = errors.New("Docker console interrupted")
	}

	return result
}

// A requested action need not have reached its container: a Steam update can
// still be checking the running game. The action only tells the stream which
// process may appear. Read under the entry lock.
func (e *entry) pendingConsole() model.LogPhase {
	if e.Status.Busy {
		switch e.Status.Operation {
		case model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionReinstall:
			return model.LogInstallation
		case model.ServerActionRestore:
			if !e.Installed { // a portable save-data restore may install the game
				return model.LogInstallation
			}
		case model.ServerActionStart, model.ServerActionRestart, model.ServerActionUpdateRuntime:
			return model.LogRuntime
		}
	}

	return ""
}

// Bound Docker inspection separately from the caller's deadline so a stalled
// lookup still leaves time to read a retained installer tail.
func (m *Manager) consoleContainer(ctx context.Context, id string, pending model.LogPhase, waitForInstaller bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, consoleInspectTimeout)
	defer cancel()

	game := container(id)
	if pending == model.LogInstallation {
		name := game + "-install"
		if exists, err := m.containers().ContainerExists(ctx, name); exists || err != nil {
			return name, err
		}

		if waitForInstaller {
			return "", nil
		}
	}

	if exists, err := m.containers().ContainerExists(ctx, game); exists || err != nil {
		return game, err
	}

	return "", nil
}

// With no container, the installer tail is the only retained console. If Docker
// cannot answer, require a completed operation that actually observed the game
// absent; a failed Steam preflight, for example, may have left it running.
// The caller holds the entry lock, so an incoming install cannot reuse an old tail.
func (m *Manager) retainedConsole(ctx context.Context, id string, e *entry, lookupErr error) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if e.pendingConsole() != "" || errors.Is(lookupErr, context.Canceled) {
		return nil, lookupErr
	}

	s := &e.Status
	if lookupErr != nil && (s.Busy || !s.ContainerAbsent || s.OperationState == "" ||
		(s.State != model.RuntimeStateNotInstalled && s.State != model.RuntimeStateStopped)) {
		return nil, lookupErr
	}

	data, err := readInstallerTail(m.root(id))
	if err != nil {
		if lookupErr != nil {
			return nil, lookupErr // no usable saved tail; keep the inspection failure
		}

		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}

		return nil, errors.New("installer output unavailable")
	}

	return data, ctx.Err()
}

// StreamConsole follows the current game or installer without holding lifecycle locks.
func (m *Manager) StreamConsole(ctx context.Context, d model.Deployment, emit func(string) error) error {
	if !utils.IsValidResourceID(d.ServerID) {
		return errors.New("invalid server identity")
	}

	state, err := m.load(d.ServerID)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()

	ticker := time.NewTicker(consoleContainerPollInterval)
	defer ticker.Stop()

	var (
		seen   *hostConsoleLog
		offset int64
	)

	flushHostConsole := func(log *hostConsoleLog) error {
		if log == nil {
			return nil
		}

		if seen != log {
			seen, offset = log, 0
		}

		text, next := log.since(offset)
		offset = next

		if text == "" {
			return nil
		}

		return emit(text)
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		if state.mu.TryLock() {
			pending, operationID := state.pendingConsole(), state.Status.OperationID
			// Steam pulls the installer before stopping the game. Following the
			// old game would hide the rest of the pull and the new installer.
			waitForInstaller := state.Status.Operation == model.ServerActionUpdate && d.Ember.Installer.IsSteamCMD()
			updatingRuntime := state.Status.Busy && state.Status.Operation == model.ServerActionUpdateRuntime
			log := state.hostConsole
			state.mu.Unlock()

			if err := flushHostConsole(log); err != nil {
				return err
			}

			// Do not attach to the old game while the runtime pull is streaming.
			if updatingRuntime {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-ticker.C:
					continue
				}
			}

			name, lookupErr := m.consoleContainer(ctx, d.ServerID, pending, waitForInstaller)

			if err := ctx.Err(); err != nil {
				return err
			}

			state.mu.Lock()
			if state.Status.OperationID != operationID || state.pendingConsole() != pending {
				state.mu.Unlock()
				continue
			}

			if lookupErr == nil && name != "" {
				// The pull may have finished while Docker was checking the container.
				log = state.hostConsole
				state.mu.Unlock()

				if err := flushHostConsole(log); err != nil {
					return err
				}

				provider, ok := m.hostProvider().(interface {
					Follow(context.Context, string, func(string) error) error
				})
				if !ok {
					return errors.New("console streaming unavailable")
				}

				return provider.Follow(ctx, name, emit)
			}

			data, err := m.retainedConsole(ctx, d.ServerID, state, lookupErr)
			failure := state.Status.Error
			state.mu.Unlock()

			if err != nil {
				return err
			}

			if pending == "" {
				if data != nil {
					return emit(string(data))
				}

				if failure != "" {
					return emit(failure + "\n")
				}

				return nil
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
