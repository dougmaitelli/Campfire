package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"campfire/internal/shared/model"
)

func (m *Manager) install(ctx context.Context, d model.Deployment, e *entry) error {
	if err := m.pullInstallImages(ctx, d, e); err != nil {
		return err
	}

	return m.installWithPreparedImages(ctx, d, e)
}

func (m *Manager) installWithPreparedImages(ctx context.Context, d model.Deployment, e *entry) error {
	defer m.folderSizes.Invalidate(d.ServerID, ".")

	volume, err := m.volume(d.ServerID)
	if err != nil {
		return err
	}

	if strings.ContainsAny(volume, ",\n") {
		return errors.New("runtime path cannot contain commas or newlines")
	}

	if err := os.MkdirAll(volume, 0700); err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	seccomp, err := m.seccompPath()
	if err != nil {
		return err
	}
	// A failed installer keeps its files. Explicit retry reruns its script in that directory.
	if installer := d.Ember.Installer; installer != nil {
		if m.namespace != nil {
			if err := m.AllowDockerTraversal(ctx, m.root(d.ServerID)); err != nil {
				return err
			}
			// The installer runs as namespace root, including on an explicit retry.
			if err := os.Lchown(volume, m.namespace.uid, m.namespace.gid); err != nil {
				return err
			}
		}

		if err := m.markInstallerContainer(d.ServerID, e, true); err != nil {
			return err
		}

		name := container(d.ServerID) + "-install"
		if err := m.containers().RemoveContainer(ctx, name, true); err != nil && !errors.Is(err, ErrContainerNotFound) {
			return err
		}

		m.progress(d.ServerID, e, "Running Ember installer")

		image := installerImage(installer)
		output, runErr := m.containers().RunInstaller(ctx, InstallerContainerSpec{Deployment: d, Volume: volume, SeccompProfile: seccomp, Image: image})
		m.rememberImage(d.ServerID, image, e)

		err = runErr
		if runErr != nil {
			err = &runtimeFailure{code: model.RuntimeInstallerFailed, cause: runErr, message: "The installer script failed. Review the installer output for details."}
		}

		if logs, ok := m.hostProvider().(interface {
			TimestampedLogs(context.Context, string) (string, error)
		}); ok {
			capture, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if timestamped, captureErr := logs.TimestampedLogs(capture, container(d.ServerID)+"-install"); captureErr == nil {
				output = timestamped
			}

			cancel()
		}

		logErr := writeAtomic(filepath.Join(m.root(d.ServerID), "installer.log"), []byte(output), 0600)
		m.drainInstallerLogs(d.ServerID)

		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		cleanupErr := m.containers().RemoveContainer(cleanup, name, true)

		stop()

		if cleanupErr != nil && !errors.Is(cleanupErr, ErrContainerNotFound) {
			return errors.Join(err, cleanupErr)
		}

		if persistErr := m.markInstallerContainer(d.ServerID, e, false); persistErr != nil {
			return errors.Join(err, persistErr)
		}

		if err != nil {
			return err
		}

		if logErr != nil {
			return errors.New("could not save installer output")
		}
	}

	m.progress(d.ServerID, e, "Applying configuration and file ownership")

	if err := configure(volume, d); err != nil {
		return err
	}

	if err := m.Ownership(volume, d.Ember.User); err != nil {
		return err
	}

	if err := m.checkDiskAllocation(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	if err := m.prepareQuota(ctx, volume, d.Configuration.DiskMB); err != nil {
		return err
	}

	e.mu.Lock()
	if e.interrupted || ctx.Err() != nil {
		e.mu.Unlock()
		return context.Canceled
	}

	e.Installed, e.UpdateIncomplete = true, false

	if d.Ember.Installer.IsSteamCMD() {
		m.steam.invalidate(d.Ember.Installer.AppID)
	}
	e.mu.Unlock()

	return nil
}
