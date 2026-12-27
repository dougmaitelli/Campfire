package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

func (m *Manager) perform(ctx context.Context, d model.Deployment, action model.ServerAction, e *entry) error {
	switch action {
	case model.ServerActionInstall:
		return m.install(ctx, d, e)
	case model.ServerActionStart:
		return m.start(ctx, d, e)
	case model.ServerActionRestart:
		if err := m.stop(ctx, d); err != nil {
			return err
		}

		return m.start(ctx, d, e)
	case model.ServerActionStop:
		return m.stop(ctx, d)
	case model.ServerActionKill:
		state, err := m.inspect(ctx, d.ServerID)
		if err != nil {
			return err
		}

		if stoppedOrMissing(state) {
			return nil
		}

		return m.withRestartDisabled(ctx, d.ServerID, func() error {
			return m.containers().StopContainer(ctx, ContainerStop{ServerID: d.ServerID, Signal: "SIGKILL"})
		})
	case model.ServerActionDelete:
		defer m.folderSizes.Invalidate(d.ServerID, ".")

		m.stopLogMonitor(d.ServerID)
		m.progress(d.ServerID, e, "Removing containers")

		for _, name := range []string{container(d.ServerID) + "-install", container(d.ServerID)} {
			if err := m.containers().RemoveContainer(ctx, name, true); err != nil && !errors.Is(err, ErrContainerNotFound) {
				return err
			}
		}

		// Backups have an independent lifetime. Keep their directory and the
		// saved runtime identity so retained archives remain readable on retries.
		for _, name := range []string{"data", restorePreviousDir} {
			if err := m.removeGameData(ctx, filepath.Join(m.root(d.ServerID), name)); err != nil {
				return err
			}
		}

		if err := m.cleanInterruptedRestoreStages(ctx, d.ServerID); err != nil {
			return err
		}

		e.mu.Lock()
		e.closeUploads()
		e.Installed, e.UpdateIncomplete = false, false
		e.RuntimeImageRef, e.RuntimeImageID = "", ""
		e.Revision = ""
		e.RunningResources = nil
		e.LastVerifiedQuotaMB = nil
		e.AccountedDiskMB = nil
		e.mu.Unlock()

		return m.forgetCrashes(d.ServerID)
	}

	return errors.New("unsupported runtime operation")
}

func (m *Manager) start(ctx context.Context, d model.Deployment, e *entry) error {
	return m.startImage(ctx, d, e, "")
}

func (m *Manager) startImage(ctx context.Context, d model.Deployment, e *entry, imageID string) error {
	env := environment(d)

	// Previously saved deployments can still contain Windows line endings.
	template := utils.NormalizeCRLF(d.Ember.Startup)

	startup, err := model.Startup(template, env)
	if err != nil {
		return err
	}

	if err := m.requireRestoreRecoveryClear(d.ServerID, "starting"); err != nil {
		return err
	}

	state, err := m.inspect(ctx, d.ServerID)
	if err != nil {
		return err
	}

	if state == "running" {
		volume, err := m.volume(d.ServerID)
		if err != nil {
			return err
		}

		return m.resizeMountedQuota(ctx, volume, d.Configuration.DiskMB)
	}

	if imageID == "" {
		imageID, err = m.launchImage(ctx, d, e)
		if err != nil {
			return err
		}
	}

	if state != "missing" {
		if err := m.containers().RemoveContainer(ctx, container(d.ServerID), false); err != nil {
			return err
		}
	}

	volume, err := m.volume(d.ServerID)
	if err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	if err := m.checkDiskAllocation(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	if err := configure(volume, d); err != nil {
		return err
	}

	if err := m.Ownership(volume, d.Ember.User); err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	seccomp, err := m.seccompPath()
	if err != nil {
		return err
	}

	if err := m.AllowDockerTraversal(ctx, m.root(d.ServerID)); err != nil {
		return err
	}

	env["STARTUP"] = startup
	if d.Ember.StartupMode == model.StartupImage {
		// Wings gives the image the template; its launcher handles expansion.
		env["STARTUP"] = template
	}
	// Images may launch their own Tini beneath Docker's PID 1 init process.
	env["TINI_SUBREAPER"] = "1"

	spec := GameContainerSpec{Deployment: d, ImageID: imageID, Volume: volume, SeccompProfile: seccomp, Startup: startup, Environment: env}
	if d.Configuration.GameIntegration && m.GameIntegrationMount != nil {
		directory, err := m.GameIntegrationMount(d.ServerID)
		if err != nil {
			return err
		}

		if !filepath.IsAbs(directory) || strings.ContainsAny(directory, ",\x00") || d.Ember.WorkDir == "/run" || strings.HasPrefix(d.Ember.WorkDir, "/run/campfire-game") {
			return errors.New("invalid game integration mount")
		}

		spec.IntegrationDirectory = directory
		env["CAMPFIRE_GAME_SOCKET"] = "/run/campfire-game/publish.sock"
	}

	m.progress(d.ServerID, e, "Creating container")

	if err := m.containers().CreateGame(ctx, spec); err != nil {
		return err
	}

	err = m.containers().StartContainer(ctx, container(d.ServerID))
	if err == nil {
		e.mu.Lock()
		if e.PendingRuntimeUpdate == nil {
			e.selectImage(d.Configuration.Image, imageID)
		}

		e.Revision = model.ContainerRevision(d)
		e.RunningResources = d.Configuration.RunningResources()

		e.AccountedDiskMB = nil
		if m.Quota == nil {
			e.AccountedDiskMB = &d.Configuration.DiskMB
		}
		e.mu.Unlock()
	}

	return err
}

func (m *Manager) stop(ctx context.Context, d model.Deployment) error {
	signal, err := model.StopSignal(d.Ember.Stop)
	if err != nil {
		return err
	}

	state, err := m.inspect(ctx, d.ServerID)
	if err != nil {
		return err
	}

	if stoppedOrMissing(state) {
		return nil
	}

	return m.stopActive(ctx, d, state, signal)
}

func (m *Manager) stopActive(ctx context.Context, d model.Deployment, state, signal string) error {
	var sendCommand func() error

	if state == "running" && d.Ember.Stop != "" && !strings.HasPrefix(d.Ember.Stop, "^") {
		input, ok := m.hostProvider().(interface {
			Input(context.Context, string, string) error
		})
		if !ok {
			return errors.New("ember stop command requires console input")
		}

		command, err := StopCommand(d)
		if err != nil {
			return err
		}

		sendCommand = func() error { return input.Input(ctx, container(d.ServerID), command) }
	}

	return m.withRestartDisabled(ctx, d.ServerID, func() error { return m.stopGame(ctx, d.ServerID, signal, sendCommand) })
}

func (m *Manager) stopGame(ctx context.Context, id, signal string, sendCommand func() error) error {
	stop := ContainerStop{ServerID: id, TimeoutSeconds: 30}

	if sendCommand != nil {
		if err := sendCommand(); err != nil {
			// A crash between inspect and attach must not prevent a manual stop.
			return m.containers().StopContainer(ctx, stop)
		}

		deadline := time.NewTimer(30 * time.Second)
		defer deadline.Stop()

		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()

		waiting := true
		for waiting {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-deadline.C:
				waiting = false
			case <-ticker.C:
				state, err := m.inspect(ctx, id)
				if err != nil {
					return err
				}

				if stoppedOrMissing(state) {
					return nil
				}

				if state != "running" {
					waiting = false
				}
			}
		}
	}

	stop.Signal = signal

	return m.containers().StopContainer(ctx, stop)
}
