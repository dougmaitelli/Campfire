package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"campfire/internal/shared/model"
)

// Pull each configured reference once, including when it is already cached.
func (m *Manager) pullInstallImages(ctx context.Context, d model.Deployment, e *entry) error {
	m.progress(d.ServerID, e, "Pulling current images")

	images := []string{d.Configuration.Image}
	if i := d.Ember.Installer; i != nil && installerImage(i) != d.Configuration.Image {
		images = append(images, installerImage(i))
	}

	for _, image := range images {
		if err := m.pullImage(ctx, e, image); err != nil {
			return fmt.Errorf("pull image %s: %w", image, err)
		}
	}

	return nil
}

// A failed installer leaves the server uninstalled until a successful retry.
// Clean installs clear only game files; local backups remain available.
func (m *Manager) reinstallMode(ctx context.Context, d model.Deployment, e *entry, action model.ServerAction, clean bool) error {
	if _, err := os.Lstat(filepath.Join(m.root(d.ServerID), "restore-previous")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("previous restore data requires operator recovery before reinstalling")
	}

	steamUpdate := action == model.ServerActionUpdate && d.Ember.Installer.IsSteamCMD()
	if steamUpdate {
		image := installerImage(d.Ember.Installer)
		m.progress(d.ServerID, e, "Fetching current SteamCMD installer before stopping game")

		if err := m.pullImage(ctx, e, image); err != nil {
			return fmt.Errorf("prepare SteamCMD installer: %w", err)
		}

		m.progress(d.ServerID, e, "Stopping game for SteamCMD update")

		if err := m.stop(ctx, d); err != nil {
			return err
		}
	}

	if err := m.backupStopped(ctx, d.ServerID); err != nil {
		return err
	}

	output, err := m.Docker.Run(ctx, nil, "rm", container(d.ServerID))
	if err != nil && !bytes.Contains(bytes.ToLower([]byte(output)), []byte("no such")) {
		return err
	}

	e.mu.Lock()

	e.Installed, e.Revision = false, ""

	e.RunningResources, e.AccountedDiskMB, e.LastVerifiedQuotaMB = nil, nil, nil
	if steamUpdate {
		e.UpdateIncomplete = true
	}

	err = m.persist(d.ServerID, e)
	e.mu.Unlock()

	if err != nil {
		return err
	}

	if !steamUpdate {
		if err := m.pullInstallImages(ctx, d, e); err != nil {
			return err
		}
	}

	if clean {
		m.progress(d.ServerID, e, "Removing game files for clean install")

		output, err := m.Docker.Run(ctx, nil, "rm", "--force", container(d.ServerID)+"-install")
		if err != nil && !bytes.Contains(bytes.ToLower([]byte(output)), []byte("no such")) {
			return err
		}

		volume, err := m.volume(d.ServerID)
		if err != nil {
			return err
		}
		// Keep the volume directory itself so its quota assignment is preserved.
		root, err := os.OpenRoot(volume)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}

		if err == nil {
			defer func() { _ = root.Close() }()

			dir, err := root.Open(".")
			if err != nil {
				return err
			}

			names, readErr := dir.Readdirnames(-1)
			_ = dir.Close()

			if readErr != nil {
				return readErr
			}

			for _, name := range names {
				if err := root.RemoveAll(name); err != nil {
					return err
				}
			}
		}
	}

	return m.installWithPreparedImages(ctx, d, e)
}
