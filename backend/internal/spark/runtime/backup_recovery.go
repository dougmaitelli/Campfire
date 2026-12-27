package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"campfire/internal/shared/model"
	"campfire/internal/shared/workprogress"
)

const (
	restorePreviousDir  = "restore-previous"
	restoreCommitMarker = "restore-committed"
)

func (m *Manager) requireRestoreRecoveryClear(id, operation string) error {
	if _, err := os.Lstat(filepath.Join(m.root(id), restorePreviousDir)); !errors.Is(err, os.ErrNotExist) {
		return errors.New("previous restore data requires operator recovery before " + operation)
	}

	return nil
}

func (m *Manager) publishRestore(ctx context.Context, id string, e *entry, stage string, mode model.BackupMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := m.backupStopped(ctx, id); err != nil {
		return err
	}

	if err := m.requireRestoreRecoveryClear(id, "another restore"); err != nil {
		return err
	}

	state, err := m.inspect(ctx, id)
	if err != nil {
		return errors.New("could not inspect stopped container")
	}

	if state != "missing" {
		if err := m.containers().RemoveContainer(ctx, container(id), false); err != nil {
			return errors.New("could not remove stopped container; original game data was preserved")
		}
	}

	m.progress(id, e, "Replacing game data")
	workprogress.New(ctx, workprogress.Committing, 0)

	volume, err := m.volume(id)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(volume, 0700); err != nil {
		return err
	}

	root := m.root(id)
	previous := filepath.Join(root, restorePreviousDir)

	if err := os.Rename(volume, previous); err != nil {
		return errors.New("could not preserve original game data")
	}

	if err := syncBackupDirectory(root); err != nil {
		_ = os.Rename(previous, volume)
		return errors.New("could not synchronize preserved game data; inspect restore-previous before retrying")
	}

	if err := os.Rename(stage, volume); err != nil {
		if rollbackErr := os.Rename(previous, volume); rollbackErr != nil {
			return errors.New("restore failed; original data is preserved in restore-previous and requires operator recovery")
		}

		return errors.New("restore failed; original game data was preserved")
	}

	if err := syncBackupDirectory(root); err != nil {
		return errors.New("restored data synchronization failed; original data remains in restore-previous for operator recovery")
	}

	if err := writeAtomic(filepath.Join(root, restoreCommitMarker), []byte(mode), 0600); err != nil {
		return errors.New("could not record restoration commit; original data remains in restore-previous")
	}

	if err := syncBackupDirectory(root); err != nil {
		return errors.New("could not synchronize restoration commit; original data remains in restore-previous")
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	return m.recoverCommittedRestore(id, e)
}

// If publication was interrupted between renames, preserve both directories
// until an operator recovers or explicitly deletes the server.
func (m *Manager) cleanInterruptedRestoreStages(ctx context.Context, id string) error {
	root := m.root(id)
	if _, err := os.Lstat(filepath.Join(root, restorePreviousDir)); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), ".restore-") {
			if err := m.removeGameData(ctx, filepath.Join(root, entry.Name())); err != nil {
				return err
			}
		}
	}

	return nil
}

// The marker outlives filesystem replacement until installed state is durable.
// Recovery is safe whether the previous directory was removed or still exists.
func (m *Manager) recoverCommittedRestore(id string, e *entry) error {
	marker := filepath.Join(m.root(id), restoreCommitMarker)

	info, err := os.Lstat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil || !info.Mode().IsRegular() {
		return errors.New("could not read restoration commit marker")
	}

	// Empty markers from older versions carry no proof of a full restore.
	if info.Size() > 32 {
		return errors.New("invalid restoration commit marker")
	}

	mode, err := os.ReadFile(marker)
	if err != nil {
		return err
	}

	switch model.BackupMode(mode) {
	case model.BackupModeFull:
		e.UpdateIncomplete = false
	case "", model.BackupModeSavedata:
	default:
		return errors.New("invalid restoration commit mode")
	}

	// The durable marker commits the replacement, even if a subsequent
	// state write or cleanup fails. No game upload belongs to the new volume.
	e.closeGameUploads()

	e.Installed = true
	if err := m.persist(id, e); err != nil {
		return err
	}

	if err := syncBackupDirectory(m.root(id)); err != nil {
		return err
	}

	if err := m.removeGameData(m.ctx, filepath.Join(m.root(id), restorePreviousDir)); err != nil {
		return fmt.Errorf("game data restored; previous data cleanup requires operator attention: %w", err)
	}

	if err := os.Remove(marker); err != nil {
		return err
	}

	return syncBackupDirectory(m.root(id))
}
