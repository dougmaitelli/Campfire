//go:build !production

package devspark

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/devfixture"
	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
	"campfire/internal/spark/agent"
	sparkruntime "campfire/internal/spark/runtime"

	"gorm.io/gorm"
)

// Legacy moves exchanged JSON snapshots, not Spark's tar.gz format. Convert
// the frozen export once, update both peers and the coordinator together, and
// never apply an offset or digest belonging to one format to the other.
func importTransfers(ctx context.Context, tx *gorm.DB, stage string, at time.Time, pending pendingBackups, placements map[string]importedPlacement) error {
	var ids []string
	// A copy can already have a hashed source before its first Prepare reaches
	// the target. It needs reconciliation even without a mock_transfers row.
	if err := tx.Raw(`SELECT id FROM mock_transfers UNION
		SELECT id FROM server_jobs WHERE type = ? AND step = ? AND status IN ?`,
		model.JobCopy, model.JobCopying, []model.JobStatus{model.JobPending, model.JobRunning, model.JobFailed}).Scan(&ids).Error; err != nil {
		return err
	}

	for _, id := range ids {
		// The old runner's display-only jobs never owned Spark checkpoints.
		// Leave their coordinator history (including simulated progress) intact.
		if isJobExample(id) {
			continue
		}

		if !utils.IsValidResourceID(id) {
			return errors.New("invalid stored job identity")
		}

		var job database.ServerJob

		err := tx.Take(&job, "id = ?", id).Error
		if err == nil && !job.Active() {
			continue
		} // panel history needs no Spark lock

		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		var peers []transferRecord
		if err := tx.Where("id = ?", id).Find(&peers).Error; err != nil {
			return err
		}

		if err := importJob(ctx, tx, stage, peers, job, at, pending, placements); err != nil {
			return fmt.Errorf("import Spark job %s: %w", id, err)
		}
	}

	return nil
}

func importJob(ctx context.Context, tx *gorm.DB, stage string, peers []transferRecord, job database.ServerJob, at time.Time, pending pendingBackups, placements map[string]importedPlacement) (resultErr error) {
	var source, target *transferRecord

	for i := range peers {
		p := &peers[i]
		if _, err := nodePath(stage, p.SparkID, p.ServerID); err != nil {
			return err
		}

		switch p.State {
		case model.JobStateAbsent:
			continue
		case model.JobStateReady, model.JobStateRetired, model.JobStateReleased:
			if source != nil {
				return errors.New("multiple transfer sources")
			}

			source = p
		case model.JobStateActive, model.JobStateReceiving, model.JobStateImported, model.JobStatePublished, model.JobStateFailed, model.JobStateCorrupt, model.JobStateDiscarded:
			if target != nil {
				return errors.New("multiple transfer destinations")
			}

			target = p
		default:
			return fmt.Errorf("unknown legacy checkpoint %q", p.State)
		}
	}

	if job.ID == "" && (source == nil || source.State != model.JobStateReady) &&
		(target == nil || target.State == model.JobStateActive || target.State == model.JobStateDiscarded) {
		// Legacy tables accumulated a row for every finished job, even after
		// the panel pruned its history. Spark has one current fence per volume;
		// never install a superseded terminal fence over an ongoing job.
		return nil
	}

	if job.ID != "" {
		if source != nil && (source.ServerID != job.SourceServerID || source.SparkID != job.SourceSparkID || job.Type != model.JobTransfer) {
			return errors.New("source does not match coordinator")
		}

		if target != nil {
			if target.ServerID != job.TargetServerID || target.SparkID != job.TargetSparkID {
				return errors.New("target does not match coordinator")
			}

			// The old host set archive metadata only on prepare. A discard
			// arriving first persisted an empty receipt for either job type.
			if job.Type == model.JobCopy && job.Status == model.JobCancelling && target.State == model.JobStateDiscarded &&
				target.ArchiveFormat == "" && target.ArchiveName == "" && target.Size == 0 && target.Digest == "" && len(target.Data) == 0 {
				target.ArchiveFormat = "backup"
			}

			if (target.ArchiveFormat == "backup") != (job.Type == model.JobCopy) {
				return errors.New("target does not match coordinator")
			}
		}
	}

	if job.Type == model.JobCopy || target != nil && target.ArchiveFormat == "backup" {
		if target != nil {
			cancelledBeforePrepare := target.State == model.JobStateDiscarded && target.ArchiveName == ""
			if source != nil || !cancelledBeforePrepare && (!model.BackupName(target.ArchiveName) ||
				job.ID != "" && target.ArchiveName != model.CopyArchiveName(job.ID)) {
				return errors.New("invalid copy checkpoint")
			}

			if job.ID != "" && job.Status != model.JobCancelling {
				switch target.State {
				case model.JobStateReceiving, model.JobStateCorrupt, model.JobStateFailed:
					if job.Step != model.JobCopying {
						return errors.New("unpublished copy receipt outside the upload step")
					}
				case model.JobStatePublished:
					if job.Digest == "" {
						return errors.New("published copy is missing its coordinator identity")
					}
				}
			}

			if job.Digest != "" && target.State != model.JobStateDiscarded && (target.Digest != job.Digest || target.Size != job.TotalBytes) {
				return errors.New("copy archive does not match coordinator")
			}
		}

		if job.Step == model.JobCopying && job.Status != model.JobCancelling && (target == nil || target.State != model.JobStatePublished) {
			if err := importCopySource(tx, stage, job, target, pending); err != nil {
				return err
			}
		}

		if target == nil {
			return nil
		}

		switch target.State {
		case model.JobStateReceiving, model.JobStateCorrupt, model.JobStateFailed:
			if target.Size < 1 || int64(len(target.Data)) > target.Size {
				return errors.New("invalid backup receipt size")
			}

			if err := writeReceipt(stage, target, bytes.NewReader(target.Data), int64(len(target.Data))); err != nil {
				return err
			}
		case model.JobStatePublished:
			// The old receiver unpacked the archive into a new backup row with
			// its own CreatedAt. Re-encoding that row can change even a text-only
			// archive's digest; the immutable receipt survives until activation.
			sum := sha256.Sum256(target.Data)
			if target.Size <= 0 || int64(len(target.Data)) != target.Size || hex.EncodeToString(sum[:]) != target.Digest {
				return errors.New("published copy archive identity mismatch")
			}

			key := legacyBackupKey{target.SparkID, target.ServerID, target.ArchiveName}

			b := backupRecord{ServerID: key.server, Name: key.name, Archive: target.Data, Size: target.Size}
			if err := validateArchivedBackup(b); err != nil {
				return fmt.Errorf("backup %s/%s: %w", key.server, key.name, err)
			}

			if err := writePublishedBackup(tx, stage, key, target.Data, pending); err != nil {
				return err
			}

			// A published copy also identifies its source. Keep the exact
			// bytes at both locations if the original still exists.
			sourceKey := legacyBackupKey{job.SourceSparkID, job.SourceServerID, key.name}
			if job.Digest == target.Digest && pending[sourceKey] {
				if err := writePublishedBackup(tx, stage, sourceKey, target.Data, pending); err != nil {
					return err
				}
			}
		case model.JobStateActive, model.JobStateDiscarded:
		default:
			return errors.New("invalid copy transfer state")
		}

		return saveCheckpoint(stage, target, model.JobTarget, false)
	}

	if target != nil && target.ArchiveFormat != "" {
		return errors.New("unsupported legacy transfer format")
	}

	if source == nil || source.State != model.JobStateReady {
		if target != nil {
			if target.State != model.JobStateDiscarded && target.State != model.JobStateActive {
				return errors.New("in-flight transfer is missing its frozen export")
			}

			if err := saveCheckpoint(stage, target, model.JobTarget, false); err != nil {
				return err
			}
		}

		if source != nil {
			if source.State == model.JobStateRetired && job.ID != "" {
				// Activation moved the sole legacy runtime row. The coordinator
				// still needs the original placement to replay acknowledged cleanup.
				if _, err := jobDeployment(ctx, tx, stage, source, job); err != nil {
					return err
				}
			}

			return saveCheckpoint(stage, source, model.JobSource, false)
		}

		return nil
	}

	old := source.Data
	oldSize := int64(len(old))

	sum := sha256.Sum256(old)
	if oldSize == 0 || oldSize != source.Size || hex.EncodeToString(sum[:]) != source.Digest {
		return errors.New("invalid frozen transfer export")
	}

	if target != nil && (target.ServerID != source.ServerID || target.State != model.JobStateDiscarded && (target.Size != source.Size || target.Digest != source.Digest)) {
		return errors.New("transfer peer identity mismatch")
	}

	var envelope transferPayload
	if err := json.Unmarshal(old, &envelope); err != nil {
		return err
	}

	record := envelope.Runtime
	if envelope.ID != "" && envelope.ID != source.ID || record.ServerID != source.ServerID || record.SparkID != source.SparkID {
		return errors.New("transfer snapshot identity mismatch")
	}

	for _, b := range envelope.Backups {
		if b.ServerID != record.ServerID || !model.BackupName(b.Name) {
			return errors.New("invalid transferred backup identity")
		}
	}

	sd := model.Deployment(record.Deployment)
	if sd.ServerID != record.ServerID || sd.Configuration.SparkID != record.SparkID {
		return errors.New("transfer snapshot deployment placement mismatch")
	}

	if target != nil && target.State == model.JobStateActive {
		// Activation moved the sole live row to the destination. The frozen
		// export still owns the source's delivered settings, even if the panel
		// has since edited or removed the Ember.
		if err := importSnapshot(ctx, tx, stage, record, envelope.Backups, at, ""); err != nil {
			return err
		}
	} else {
		current, err := jobDeployment(ctx, tx, stage, source, job)
		if err != nil {
			return err
		}

		if sd.Configuration.EmberID != current.Configuration.EmberID {
			return errors.New("transfer snapshot Ember mismatch")
		}
	}

	scratch, err := os.MkdirTemp(stage, ".snapshot-")
	if err != nil {
		return err
	}

	defer func() { resultErr = errors.Join(resultErr, devfixture.RemoveWorldDirectory(scratch)) }()

	if err := writeSnapshot(ctx, tx, stage, scratch, record, envelope.Backups, at); err != nil {
		return err
	}

	path := receiptPath(stage, source)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}

	hash := sha256.New()
	installed := record.State == model.RuntimeStateStopped
	err = sparkruntime.EncodeTransfer(ctx, io.MultiWriter(f, hash), scratch, sd, source.ID, installed, record.FileModes)

	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}

	info, err := os.Stat(path)
	if err != nil {
		return err
	}

	source.Size, source.Digest = info.Size(), hex.EncodeToString(hash.Sum(nil))
	if err := saveCheckpoint(stage, source, model.JobSource, installed); err != nil {
		return err
	}

	// The source can finish exporting before the coordinator's first Prepare.
	// Saving history must not reserve the destination or skip its preflight.
	dest := record

	dest.SparkID = job.TargetSparkID
	if target != nil {
		dest.SparkID = target.SparkID
	}

	var containerID string
	if p := placements[source.ServerID]; p.spark == source.SparkID && record.StartedAt != 0 &&
		p.startedAt == record.StartedAt && p.legacyExecution == legacyRuntimeExecution(record.LogObservation) {
		containerID = p.containerID
	}

	dest.ContainerAbsent = dest.State != model.RuntimeStateStopped || dest.Logs == "" && containerID == ""

	pendingHistory := target == nil

	var received int64

	if target != nil {
		target.Size, target.Digest = source.Size, source.Digest
		switch target.State {
		case model.JobStateReceiving, model.JobStateFailed, model.JobStateImported, model.JobStateCorrupt:
			n := int64(len(target.Data))
			if n > oldSize {
				return errors.New("overlong incoming archive")
			}

			if target.State != model.JobStateCorrupt && !bytes.Equal(target.Data, old[:n]) {
				return errors.New("incoming bytes do not match the frozen export")
			}
			// Keep a complete receipt complete. A partial JSON receipt has no byte
			// equivalent in a gzip stream: retain a bounded, verified prefix and
			// resume from the actual length reported by Spark's filesystem receiver.
			if n == oldSize {
				received = source.Size
			} else {
				received = min(n, source.Size-1)
			}

			if target.State == model.JobStateCorrupt {
				received = 0
			}

			if err := copyReceipt(stage, source, target, received); err != nil {
				return err
			}

			if target.State == model.JobStateImported {
				if n != oldSize {
					return errors.New("incomplete imported archive")
				}

				d, err := jobDeployment(ctx, tx, stage, target, job)
				if err != nil {
					return err
				}

				if d.Configuration.EmberID != sd.Configuration.EmberID {
					return errors.New("destination Ember mismatch")
				}

				dest.Deployment = storedDeployment(d)
				if err := importSnapshot(ctx, tx, stage, dest, envelope.Backups, at, containerID); err != nil {
					return err
				}
			} else {
				pendingHistory = true
			}
		case model.JobStateActive:
			received = source.Size
		case model.JobStateDiscarded:
		default:
			return errors.New("invalid move destination checkpoint")
		}

		if err := saveCheckpoint(stage, target, model.JobTarget, installed && (target.State == model.JobStateImported || target.State == model.JobStateActive)); err != nil {
			return err
		}
	}

	if pendingHistory && dest.SparkID != "" && (dest.Logs != "" || dest.LogObservation != nil) {
		if err := stageTransferHistory(frozenHistoryPath(stage, source.ServerID, source.ID), dest, containerID); err != nil {
			return err
		}
	}

	if job.ID != "" && job.Digest != "" {
		if job.Digest != hex.EncodeToString(sum[:]) || job.TotalBytes != oldSize {
			return errors.New("coordinator export identity mismatch")
		}

		return tx.Model(&job).Updates(map[string]any{"total_bytes": source.Size, "digest": source.Digest, "transferred_bytes": received}).Error
	}

	return nil
}

// This local receipt is never part of the archive or visible to a receiving
// placement. Spark publishes it only after the matching archive is imported.
type frozenTransferHistory struct {
	Target    string
	Game      *hostContainer
	Monitor   json.RawMessage `json:",omitempty"`
	Installer string
}

func stageTransferHistory(path string, r runtimeRecord, containerID string) error {
	normalizeLegacyRuntime(&r)
	frozen := frozenTransferHistory{Target: r.SparkID}

	window := sparkruntime.ImportedLogWindow{Process: sparkruntime.ProcessState{ID: containerID}}
	if r.State == model.RuntimeStateStopped && !r.ContainerAbsent {
		frozen.Game = (&containerHost{}).importedGameContainer(r, &window)
	} else if r.ConsolePhase == model.LogInstallation || r.State == model.RuntimeStateNotInstalled {
		frozen.Installer = r.Logs
	}

	var err error

	frozen.Monitor, err = sparkruntime.EncodeImportedLogHistory(r.LogObservation, window)
	if err != nil {
		return err
	}

	data, err := json.Marshal(&frozen)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}

	return os.WriteFile(path, data, 0600)
}

func frozenHistoryPath(nodes, server, job string) string {
	return filepath.Join(nodes, ".transfer-history", server, job)
}

// TransferHistoryPath is shared so releasing the source can retire the receipt
// even when cancellation never contacts the destination.
func (h *containerHost) TransferHistoryPath(server, job string) string {
	return frozenHistoryPath(filepath.Dir(h.dir), server, job)
}

// RestoreTransferHistory restores only the trusted migration sidecar, not
// metadata supplied by a remote archive. The runtime has stopped its observers
// and removed the old container; replay after an interrupted import is safe.
func (h *containerHost) RestoreTransferHistory(server string, data []byte) error {
	var frozen frozenTransferHistory
	if err := json.Unmarshal(data, &frozen); err != nil {
		return err
	}

	if frozen.Target != filepath.Base(h.dir) {
		return errors.New("frozen transfer history belongs to another Spark")
	}

	dir := filepath.Join(h.dir, "runtime", server)
	if len(frozen.Monitor) != 0 {
		if err := agentidentity.WritePrivate(filepath.Join(dir, "log-state.json"), frozen.Monitor); err != nil {
			return err
		}
	}

	if frozen.Installer != "" {
		if err := agentidentity.WritePrivate(filepath.Join(dir, "installer.log"), []byte(frozen.Installer)); err != nil {
			return err
		}
	}

	if c := frozen.Game; c != nil {
		if c.Server != server || c.Name != "campfire-"+server || c.Status != "exited" {
			return errors.New("invalid frozen game container identity")
		}

		c.wake = make(chan struct{})

		h.mu.Lock()
		defer h.mu.Unlock()

		return h.registerLocked(c)
	}

	return nil
}

// Retain each map-backed placement's restore semantics without ever replacing
// a conflicting immutable blob or re-encoding the published stream.
func writePublishedBackup(tx *gorm.DB, stage string, key legacyBackupKey, data []byte, pending pendingBackups) error {
	node, err := nodePath(stage, key.spark, key.server)
	if err != nil {
		return err
	}

	b := backupRecord{ServerID: key.server, Name: key.name}
	if pending[key] {
		if err := tx.Take(&b, "server_id = ? AND name = ?", key.server, key.name).Error; err != nil {
			return err
		}

		if err := validateLegacyBackupFiles(key.server, key.name, b.Files); err != nil {
			return err
		}

		if b.Archive == nil {
			if err := indexLegacyBackup(stage, data, b.Files); err != nil {
				return err
			}
		} else if !bytes.Equal(b.Archive, data) || b.Size != 0 && b.Size != int64(len(data)) {
			return fmt.Errorf("backup %s/%s: immutable archive does not match published copy", key.server, key.name)
		}
	}

	b.Archive, b.Size = data, int64(len(data))
	if err := writeCatalogBackup(tx, stage, filepath.Join(node, "runtime", key.server), key.spark, b, data); err != nil {
		return err
	}

	delete(pending, key)

	return nil
}

// Go's DEFLATE output has changed between toolchains. The historical map is
// the source of truth until publication; an old compressed offset isn't an
// offset into its new encoding. Stage the actual source bytes once and commit
// their identity and the receiver's progress in the same world transaction.
func importCopySource(tx *gorm.DB, stage string, job database.ServerJob, target *transferRecord, pending pendingBackups) error {
	key := legacyBackupKey{job.SourceSparkID, job.SourceServerID, model.CopyArchiveName(job.ID)}
	if !pending[key] {
		return fmt.Errorf("missing copy source backup %s/%s on %s", key.server, key.name, key.spark)
	}

	oldDigest, err := hex.DecodeString(job.Digest)
	if err != nil || len(oldDigest) != sha256.Size || job.TotalBytes < 1 || target == nil && job.TransferredBytes != 0 {
		return errors.New("invalid coordinator copy checkpoint")
	}

	if target != nil {
		switch target.State {
		case model.JobStateReceiving, model.JobStateCorrupt, model.JobStateFailed:
		default:
			return errors.New("uploading copy has an incompatible receiver state")
		}

		if target.Size < 1 || int64(len(target.Data)) > target.Size || target.Size != job.TotalBytes || target.Digest != job.Digest {
			return errors.New("invalid backup receipt identity or size")
		}
	}

	var b backupRecord
	if err := tx.Take(&b, "server_id = ? AND name = ?", key.server, key.name).Error; err != nil {
		return err
	}

	// A complete, acknowledged upload may still be waiting for Publish. A
	// verified copy of the old stream is better evidence than recompression.
	complete := b.Archive == nil && target != nil && target.State != model.JobStateCorrupt && int64(len(target.Data)) == job.TotalBytes
	if complete {
		sum := sha256.Sum256(target.Data)
		complete = bytes.Equal(sum[:], oldDigest)
	}

	if complete {
		if b.Size != 0 && b.Size != job.TotalBytes {
			return fmt.Errorf("backup %s/%s: stored copy archive does not match coordinator", key.server, key.name)
		}

		if err := indexLegacyBackup(stage, target.Data, b.Files); err != nil {
			return err
		}

		b.Archive, b.Size = target.Data, job.TotalBytes
	}

	data, err := backupArchive(b)
	if err != nil {
		return err
	}

	size, digest := int64(len(data)), job.Digest
	if !complete {
		sum := sha256.Sum256(data)
		digest = hex.EncodeToString(sum[:])
	}

	changed := size != job.TotalBytes || digest != job.Digest
	if changed && (b.Archive != nil || b.Size != 0 && b.Size != job.TotalBytes) {
		return fmt.Errorf("backup %s/%s: stored copy archive does not match coordinator", key.server, key.name)
	}

	var received int64

	if target != nil {
		if changed || target.State == model.JobStateCorrupt {
			// Start this unpublished upload again, not half-way through the old
			// stream. A stale failed-import attempt cannot fence the new bytes.
			target.State, target.Error, target.Size, target.Digest, target.Data = model.JobStateReceiving, "", size, digest, nil
		} else if !bytes.HasPrefix(data, target.Data) || target.State == model.JobStateFailed && int64(len(target.Data)) != size {
			return errors.New("incoming copy does not match its source archive")
		}

		received = int64(len(target.Data))
	}

	node, err := nodePath(stage, key.spark, key.server)
	if err != nil {
		return err
	}

	if err := writeCatalogBackup(tx, stage, filepath.Join(node, "runtime", key.server), key.spark, b, data); err != nil {
		return err
	}

	delete(pending, key)

	if !changed && received == job.TransferredBytes {
		return nil
	}

	return tx.Model(&job).Updates(map[string]any{"total_bytes": size, "digest": digest, "transferred_bytes": received}).Error
}

func jobDeployment(ctx context.Context, tx *gorm.DB, stage string, p *transferRecord, job database.ServerJob) (model.Deployment, error) {
	store := agent.ConfigurationStore{Directory: filepath.Join(stage, p.SparkID, "servers")}
	if _, err := os.Stat(filepath.Join(store.Directory, p.SparkID, p.ServerID+".json")); err == nil {
		return store.Deployment(p.SparkID, p.ServerID)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return model.Deployment{}, err
	}

	if job.ID == "" {
		return model.Deployment{}, errors.New("missing transfer placement configuration")
	}

	work, err := repository.NewTransferRepository(tx).Get(ctx, job.ID)
	if err != nil {
		return model.Deployment{}, err
	}

	cfg := work.SourceConfiguration
	if p.SparkID == work.TargetSparkID {
		cfg = work.TargetConfiguration
	}

	ember, err := repository.NewEmberRepository(tx).Get(ctx, cfg.EmberID)
	if err != nil {
		return model.Deployment{}, err
	}

	d, err := model.NewDeployment(p.ServerID, cfg, ember)
	if err != nil {
		return d, err
	}

	return d, saveDeployment(ctx, stage, p.SparkID, p.ServerID, d)
}

func writeSnapshot(ctx context.Context, tx *gorm.DB, stage, dir string, r runtimeRecord, backups []backupRecord, at time.Time) error {
	// Keep the private scratch tree readable even to an unprivileged importer.
	// EncodeTransfer uses the original permissions for its data headers instead.
	if err := validateLegacyModes(r.FileModes); err != nil {
		return err
	}

	files := legacyFiles(r)
	if files == nil {
		// The transfer always contains a data/ header, even for an empty
		// volume. Its mode is encoded separately from the scratch tree.
		files = fileTree{}
	}

	if err := writeTree(ctx, filepath.Join(dir, "data"), files, nil, legacyPermissions, at); err != nil {
		return err
	}

	for _, b := range backups {
		if err := writeBackup(tx, stage, dir, r.SparkID, b); err != nil {
			return err
		}
	}

	return nil
}
func importSnapshot(ctx context.Context, tx *gorm.DB, stage string, r runtimeRecord, backups []backupRecord, at time.Time, containerID string) error {
	if err := importVolume(ctx, stage, r, at, containerID); err != nil {
		return err
	}

	dir := filepath.Join(stage, r.SparkID, "runtime", r.ServerID)
	for _, b := range backups {
		if err := writeBackup(tx, stage, dir, r.SparkID, b); err != nil {
			return err
		}
	}

	return nil
}
func receiptPath(stage string, p *transferRecord) string {
	return filepath.Join(stage, p.SparkID, "runtime", p.ServerID, ".transfer-"+p.ID+".tar.gz")
}
func copyReceipt(stage string, source, target *transferRecord, n int64) error {
	f, err := os.Open(receiptPath(stage, source))
	if err != nil {
		return err
	}

	return errors.Join(writeReceipt(stage, target, f, n), f.Close())
}
func writeReceipt(stage string, p *transferRecord, in io.Reader, n int64) error {
	path := receiptPath(stage, p)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}

	_, err = io.CopyN(f, in, n)

	return errors.Join(err, f.Close())
}
func saveCheckpoint(stage string, p *transferRecord, role model.JobRole, installed bool) error {
	dir := filepath.Join(stage, p.SparkID, "runtime")
	if _, err := os.Lstat(filepath.Join(dir, p.ServerID, "transfer.json")); err == nil {
		return errors.New("multiple unfinished jobs own one Spark volume")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return sparkruntime.ImportJobCheckpoint(dir, model.JobResult{ID: p.ID, ServerID: p.ServerID, State: p.State, Size: p.Size, Digest: p.Digest, Error: p.Error}, role, p.ArchiveFormat, p.ArchiveName, p.Attempt, installed)
}
