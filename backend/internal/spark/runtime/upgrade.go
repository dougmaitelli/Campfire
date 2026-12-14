package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops"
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

	volume, err := m.volume(d.ServerID)
	if err != nil {
		return err
	}

	checkRetainedData := func(scan diskScan) error {
		if clean || d.Configuration.DiskMB == 0 {
			return nil
		}

		// An install retry may not have created the game directory yet.
		if _, err := os.Lstat(volume); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}

		return m.checkDiskAllocationWithScan(ctx, volume, d.Configuration.DiskMB, scan)
	}

	steamUpdate := action == model.ServerActionUpdate && d.Ember.Installer.IsSteamCMD()
	if steamUpdate {
		// Reject known excess without stopping the game, but allow transient
		// game files to disappear while a software counter is walking the tree.
		if err := checkRetainedData(liveDiskCheck); err != nil {
			return err
		}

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

	// The stopped volume includes any world save written during shutdown.
	if err := checkRetainedData(diskCheck); err != nil {
		return err
	}

	err = m.containers().RemoveContainer(ctx, container(d.ServerID), false)
	if err != nil && !errors.Is(err, ErrContainerNotFound) {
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

		if err := m.containers().RemoveContainer(ctx, container(d.ServerID)+"-install", true); err != nil && !errors.Is(err, ErrContainerNotFound) {
			return err
		}

		e.mu.Lock()
		e.closeGameUploads()
		e.mu.Unlock()

		if err := fileops.ClearRetiredDirectory(ctx, volume); err != nil {
			return err
		}
	}

	return m.installWithPreparedImages(ctx, d, e)
}
