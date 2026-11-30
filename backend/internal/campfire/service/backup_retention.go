package service

import (
	"campfire/internal/shared/validation"
	"context"
	"errors"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

func expiredBackup(row database.Backup, days int, now time.Time) bool {
	return days > 0 && time.Unix(0, row.CreatedAt).Before(now.Add(-time.Duration(days)*24*time.Hour))
}

func remoteCandidates(rows []database.Backup, p model.BackupPolicy, now time.Time) map[string]bool {
	if p.Storage != model.BackupStorageS3 {
		return nil
	}

	return retainedCopies(rows, p, true, func(row database.Backup) bool { return !row.Deleting && !row.NoRemote && (row.Local || row.Remote) }, now)
}

func (s *BackupService) reconcile(ctx context.Context, id string) error {
	if err := s.Deployment.guardServer(ctx, id); err != nil {
		return err
	}

	discoverErr := s.discover(ctx, id)

	rows, err := s.Store.List(ctx, id)
	if err != nil {
		return err
	}

	for _, row := range rows {
		// Explicit S3 deletions set NoRemote (and whole-archive deletes set Deleting).
		// Retain the durable checkpoint for uncertain automatic deletions until sync resumes.
		if row.RemoteDeleting && !row.Deleting && !row.NoRemote {
			policy, err := s.Store.Policy(ctx, id)
			if err != nil {
				return err
			}

			if policy.Storage != model.BackupStorageS3 {
				continue
			}
		}

		if row.Deleting || row.LocalDeleting || row.RemoteDeleting {
			if err := s.deleteCopies(ctx, row); err != nil {
				_ = s.Store.Update(ctx, id, row.Name, map[string]any{"error": "Deletion is pending; verify Spark and S3 availability."})
			}
		}
	}

	rows, err = s.Store.List(ctx, id)
	if err != nil {
		return err
	}

	p, err := s.Store.Policy(ctx, id)
	if err != nil {
		return err
	}

	now := time.Now()

	eligible := remoteCandidates(rows, p, now)
	for _, row := range rows {
		if eligible[row.Name] && row.Local && !row.Remote && !row.LocalDeleting && !row.RemoteDeleting {
			if err := s.upload(ctx, row); err != nil {
				_ = s.Store.Update(ctx, id, row.Name, map[string]any{"error": "S3 synchronization failed; the local archive was retained. Background sync will retry."})
			}
		}
	}

	// Re-read the inventory between physical deletions so pinning a different
	// recovery point cannot invalidate the next claim. Bound work per sweep.
	const maxClaimsPerSweep = 32
	for range maxClaimsPerSweep {
		row, err := s.claimNextRetentionDeletion(ctx, id, now, discoverErr == nil)
		if err != nil {
			return err
		}

		if row == nil {
			break
		}

		if err := s.deleteCopies(ctx, *row); err != nil {
			_ = s.Store.Update(ctx, id, row.Name, map[string]any{"error": "Retention cleanup is pending; verify Spark and S3 availability."})
		}
	}

	return discoverErr
}

func (s *BackupService) claimNextRetentionDeletion(ctx context.Context, id string, now time.Time, discovered bool) (*database.Backup, error) {
	return s.Store.ClaimRetentionDeletion(ctx, id, func(rows []database.Backup, p model.BackupPolicy) *database.Backup {
		return nextRetentionDeletion(rows, p, now, discovered)
	})
}

func nextRetentionDeletion(rows []database.Backup, p model.BackupPolicy, now time.Time, discovered bool) *database.Backup {
	eligible := remoteCandidates(rows, p, now)

	ready := func(row database.Backup) bool { return !row.Deleting && !row.LocalDeleting && !row.RemoteDeleting }
	localKeep := retainedCopies(rows, p, false, func(row database.Backup) bool { return ready(row) && row.Local }, now)

	var remoteKeep map[string]bool
	if p.Storage == model.BackupStorageS3 {
		remoteKeep = retainedCopies(rows, p, true, func(row database.Backup) bool { return ready(row) && row.Remote }, now)
	}

	for _, row := range rows {
		if row.Pinned || row.Deleting || row.LocalDeleting || row.RemoteDeleting {
			continue
		}

		removeLocal := row.Local && !localKeep[row.Name] && (!eligible[row.Name] || row.Remote)

		removeRemote := p.Storage == model.BackupStorageS3 && row.Remote && !remoteKeep[row.Name]
		if !discovered && p.Retention(row.Mode).LocalPreset != model.RetentionCustom {
			removeLocal = false
		}

		if removeLocal || removeRemote {
			row.LocalDeleting, row.RemoteDeleting = removeLocal, removeRemote

			return &row
		}
	}

	return nil
}

// Delete persists intent before deleting either copy. Failed cleanup is retried
// by the background worker without rediscovering and reuploading the archive.
func (s *BackupService) Delete(ctx context.Context, id, name string, location model.BackupStorage) error {
	return s.delete(ctx, id, name, location, "")
}

func (s *BackupService) delete(ctx context.Context, id, name string, location model.BackupStorage, expectedID string) error {
	if !model.BackupName(name) || (location != model.BackupStorageAll && location != model.BackupStorageLocal && location != model.BackupStorageS3) {
		return model.FileProblem(model.FileInvalid, validation.New("Select a backup and storage location."))
	}

	release, err := s.acquire(id)
	if err != nil {
		return err
	}
	defer release()

	if err := s.Deployment.guardServer(ctx, id); err != nil {
		return err
	}

	_ = s.discover(ctx, id)

	row, err := s.Store.Get(ctx, id, name)
	if err != nil {
		return err
	}

	if expectedID != "" && row.ID != expectedID {
		return repository.ErrAccessConflict
	}

	if row.Deleting || row.LocalDeleting || row.RemoteDeleting {
		return model.FileProblem(model.FileBusy, validation.New("Backup deletion is already pending."))
	}

	if row.Pinned {
		return model.FileProblem(model.FileConflict, validation.New("Unpin the backup before deleting it."))
	}

	row.Deleting = location == model.BackupStorageAll
	row.LocalDeleting = location == model.BackupStorageAll || location == model.BackupStorageLocal

	row.RemoteDeleting = location == model.BackupStorageAll || location == model.BackupStorageS3

	claimed, err := s.Store.BeginDeletion(ctx, id, name, repository.BackupDeletion{ArchiveID: row.ID, Local: row.LocalDeleting, Remote: row.RemoteDeleting, All: row.Deleting, DisableSync: row.RemoteDeleting})
	if err != nil {
		return err
	}

	if !claimed {
		return model.FileProblem(model.FileConflict, validation.New("Backup changed; refresh before deleting it."))
	}

	if err := s.deleteCopies(ctx, row); err != nil {
		_ = s.Store.Update(ctx, id, name, map[string]any{"error": "Deletion is pending; verify Spark and S3 availability."})
	}

	return nil
}

func (s *BackupService) deleteCopies(ctx context.Context, row database.Backup) error {
	release, err := s.Deployment.lockServer(ctx, row.ServerID)
	if err != nil {
		return err
	}
	defer release()

	if err := s.Deployment.guardServer(ctx, row.ServerID); err != nil {
		return err
	}

	status, statusErr := s.Deployment.runActionUnlocked(ctx, row.ServerID, model.ServerActionStatus, "")
	if statusErr == nil && status.Busy {
		return model.FileProblem(model.FileBusy, validation.New("Wait for the current server operation to finish."))
	}

	if row.RemoteDeleting {
		if err := s.deleteRemoteCopy(ctx, &row); err != nil {
			return err
		}
	}

	if row.LocalDeleting {
		if statusErr != nil {
			return statusErr
		}

		_, err := s.Deployment.filesUnlocked(ctx, row.ServerID, model.FileRequest{Operation: model.FileOperationBackupDelete, Path: row.Name})

		var failure *model.FileError

		missing := errors.As(err, &failure) && failure.Code == model.FileNotFound
		if err != nil && !missing {
			return err
		}

		if err := s.Store.CheckpointArchiveCopyDeletion(ctx, row, model.BackupStorageLocal); err != nil {
			return err
		}

		row.Local, row.LocalDeleting = false, false
	}

	if !row.Local && !row.Remote {
		return s.Store.Remove(ctx, row.ServerID, row.Name)
	}

	return s.Store.Update(ctx, row.ServerID, row.Name, map[string]any{"local": row.Local, "remote": row.Remote, "local_deleting": false, "remote_deleting": false, "error": ""})
}

// BeforeServerDelete inventories local bytes under the lifecycle lock and holds
// off backup workers until server deletion atomically clears the association.
// Offline Sparks fail closed. No archive is deleted, including on retries.
func (s *BackupService) BeforeServerDelete(ctx context.Context, id string) (func(), error) {
	release, err := s.acquire(id)
	if err != nil {
		return nil, err
	}

	result, err := s.Deployment.filesUnlocked(ctx, id, model.FileRequest{Operation: model.FileOperationBackupList, Path: "."})
	if err == nil {
		err = s.catalogLocal(ctx, id, result)
	}

	if err == nil {
		var rows []database.Backup

		rows, err = s.Store.List(ctx, id)
		for _, row := range rows {
			// A failed checkpoint can mean the object is already gone. Do not
			// detach and clear that uncertainty, or dispatch server deletion and
			// fence the cleanup needed to settle it. Existing cleanup can retry.
			if row.RemoteDeleting && row.StoreID != "" {
				err = model.FileProblem(model.FileBusy, validation.New("Finish pending backup copy deletion before deleting the server."))
				break
			}
		}
	}

	if err != nil {
		release()
		return nil, err
	}

	return release, nil
}
