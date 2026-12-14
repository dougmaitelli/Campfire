//go:build !production

package devspark

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/gamepath"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
	"campfire/internal/spark/agent"
	sparkruntime "campfire/internal/spark/runtime"

	"gorm.io/gorm"
)

func nodePath(stage, spark, server string) (string, error) {
	if !utils.IsValidResourceID(spark) || !utils.IsValidResourceID(server) {
		return "", errors.New("invalid stored Spark or server identity")
	}

	return filepath.Join(stage, spark), nil
}

type legacyBackupKey struct{ spark, server, name string }

type pendingBackups map[legacyBackupKey]bool

type importedPlacement struct {
	spark, containerID, legacyExecution string
	startedAt                           int64
}

func legacyRuntimeExecution(obs *model.LogObservation) string {
	if obs == nil {
		return ""
	}

	return obs.Executions[model.LogRuntime]
}

func importVolumes(ctx context.Context, tx *gorm.DB, stage string, at time.Time) error {
	var ids []string
	if err := tx.Model(&runtimeRecord{}).Pluck("server_id", &ids).Error; err != nil {
		return err
	}

	placements := make(map[string]importedPlacement, len(ids))
	for _, id := range ids {
		var r runtimeRecord
		if err := tx.Take(&r, "server_id = ?", id).Error; err != nil {
			return err
		}

		if err := recoverDeployment(ctx, tx, &r); err != nil {
			return err
		}

		if err := omitLegacyCopyStarter(tx, &r); err != nil {
			return err
		}

		var window sparkruntime.ImportedLogWindow
		if err := importVolumeHistory(ctx, stage, r, at, &window); err != nil {
			return fmt.Errorf("import volume %s: %w", id, err)
		}

		old := legacyRuntimeExecution(r.LogObservation)
		placements[id] = importedPlacement{spark: r.SparkID, containerID: window.Process.ID, legacyExecution: old, startedAt: r.StartedAt}

		if old != "" {
			if current := window.ExecutionID(); current != "" && old != current {
				if err := remapPanelExecution(tx, r, old, current); err != nil {
					return err
				}
			}
		}
	}

	var staged []transferDeployment
	if err := tx.Find(&staged).Error; err != nil {
		return err
	}

	for _, v := range staged {
		if err := saveDeployment(ctx, stage, v.SparkID, v.ServerID, model.Deployment(v.Deployment)); err != nil {
			return err
		}
	}

	var keys []struct{ ServerID, Name string }
	if err := tx.Model(&backupRecord{}).Select("server_id,name").Find(&keys).Error; err != nil {
		return err
	}

	pending := make(pendingBackups, len(keys))
	for _, key := range keys {
		spark := placements[key.ServerID].spark
		if spark == "" {
			// Detached catalog entries retain their original local-storage identity.
			var stores []string
			if err := tx.Model(&database.Backup{}).Where("local_key = ? AND local_store LIKE ?", key.ServerID+"/"+key.Name, "spark:%").Distinct().Pluck("local_store", &stores).Error; err != nil {
				return err
			}

			if len(stores) != 1 {
				return fmt.Errorf("cannot determine storage placement for backup %s/%s", key.ServerID, key.Name)
			}

			spark = strings.TrimPrefix(stores[0], "spark:")
		}

		pending[legacyBackupKey{spark, key.ServerID, key.Name}] = true
	}

	// Published copy receipts have the exact bytes. Import those first;
	// only reconstruct archives for which no authoritative receipt exists.
	if err := importTransfers(ctx, tx, stage, at, pending, placements); err != nil {
		return err
	}

	for key := range pending {
		node, err := nodePath(stage, key.spark, key.server)
		if err != nil {
			return err
		}

		var b backupRecord
		if err := tx.Take(&b, "server_id = ? AND name = ?", key.server, key.name).Error; err != nil {
			return err
		}

		if err := writeBackup(tx, stage, filepath.Join(node, "runtime", key.server), key.spark, b); err != nil {
			return err
		}
	}

	return nil
}

// Legacy Deploy created starter files even on an uninstalled copy target.
// A coordinator that has not reached Prepare still needs an empty target.
// Never bypass Spark's empty-volume check or remove a user's changed tree.
func omitLegacyCopyStarter(tx *gorm.DB, r *runtimeRecord) error {
	if len(r.Files) == 0 || r.State != model.RuntimeStateNotInstalled || len(r.FileModes) != 0 ||
		r.OperationID != "" || r.TransitionAt != 0 || r.AppliedDiskMB != nil || r.SteamBuild != 0 ||
		r.Deployment.ServerID != r.ServerID || r.Deployment.Configuration.SparkID != r.SparkID {
		return nil
	}

	var jobs []database.ServerJob
	if err := tx.Where("type = ? AND target_server_id = ? AND target_spark_id = ? AND source_server_id <> target_server_id AND status IN ? AND step IN ? AND transferred_bytes = 0",
		model.JobCopy, r.ServerID, r.SparkID, []model.JobStatus{model.JobPending, model.JobRunning, model.JobFailed},
		[]model.JobStep{model.JobPreparing, model.JobExporting, model.JobCopying}).Limit(2).Find(&jobs).Error; err != nil {
		return err
	}

	if len(jobs) != 1 {
		return nil
	}

	var receipts int64
	if err := tx.Model(&transferRecord{}).Where("id = ? AND spark_id = ?", jobs[0].ID, r.SparkID).Count(&receipts).Error; err != nil {
		return err
	}

	if receipts == 0 && isLegacyCopyStarter(*r) {
		r.Files = nil
	}

	return nil
}

func isLegacyCopyStarter(r runtimeRecord) bool {
	if r.Deployment.Ember.Installer.IsSteamCMD() {
		return r.Deployment.Ember.Installer.AppID == 896660 && len(r.Files) == 1 &&
			r.Files[".config/unity3d/IronGate/Valheim/worlds_local/Campfire.db"] == "Simulated Valheim world"
	}

	// Match the persisted historical tree, not today's editable fixture.
	// Go 1.26 and 1.27 produced different compressed bytes for its sample ZIP.
	if len(r.Files) != 22 {
		return false
	}

	tree := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(r.Files)) {
		_, _ = fmt.Fprintf(tree, "%q:%x\n", name, sha256.Sum256([]byte(r.Files[name])))
	}

	switch fmt.Sprintf("%x", tree.Sum(nil)) {
	case "f2750c19f273af7cfea544cccbc69139441f54064d9c69acbd37f70ebc23a6e9",
		"a02a51f3f54d061ef2e7401233c03fe9c330e41557dec8922f3d233e3a2071b7":
		return true
	default:
		return false
	}
}

// A very old game tree can predate saved Spark configurations. Rebuild from
// real panel inputs where available. With no such inputs, retain custody of
// the bytes but do not invent executable instructions for an orphaned volume.
func recoverDeployment(ctx context.Context, tx *gorm.DB, r *runtimeRecord) error {
	if r.Deployment.ServerID != "" {
		return nil
	}

	server, err := repository.NewServerRepository(tx).Get(ctx, r.ServerID)
	if errors.Is(err, repository.ErrServerNotFound) {
		return nil
	}

	if err != nil {
		return err
	}

	if r.SparkID == "" {
		r.SparkID = server.SparkID
	}

	server.SparkID = r.SparkID

	ember, err := repository.NewEmberRepository(tx).Get(ctx, server.EmberID)
	if err != nil {
		return err
	}

	d, err := model.NewDeployment(r.ServerID, server.ServerConfiguration, ember)
	r.Deployment = storedDeployment(d)

	return err
}

func saveDeployment(ctx context.Context, stage, spark, server string, d model.Deployment) error {
	node, err := nodePath(stage, spark, server)
	if err != nil {
		return err
	}

	if d.ServerID != server {
		return errors.New("stored deployment belongs to a different server")
	}

	store := agent.ConfigurationStore{Directory: filepath.Join(node, "servers")}
	_, err = store.Deploy(ctx, spark, d)

	return err
}

func importVolume(ctx context.Context, stage string, r runtimeRecord, at time.Time, containerID string) error {
	window := sparkruntime.ImportedLogWindow{Process: sparkruntime.ProcessState{ID: containerID}}
	return importVolumeHistory(ctx, stage, r, at, &window)
}

func remapPanelExecution(tx *gorm.DB, r runtimeRecord, old, current string) error {
	var issues []database.LogAlertIssue
	// An occurrence keeps the Spark where it was detected, even after a transfer.
	if err := tx.Where("server_id = ? AND phase = ? AND execution_id = ?", r.ServerID, model.LogRuntime, old).Find(&issues).Error; err != nil {
		return err
	}

	for _, issue := range issues {
		issue.ExecutionID, issue.Detection.ExecutionID = current, current
		if err := tx.Model(&issue).Select("ExecutionID", "Detection").Updates(&issue).Error; err != nil {
			return err
		}
	}

	return nil
}

func importVolumeHistory(ctx context.Context, stage string, r runtimeRecord, at time.Time, history *sparkruntime.ImportedLogWindow) error {
	normalizeLegacyRuntime(&r)
	return publishVolumeHistory(ctx, stage, r, at, legacyPermissions, history)
}

func normalizeLegacyRuntime(r *runtimeRecord) {
	// The former host applied power changes only on completion. Interrupted
	// starts cannot manufacture a running container; interrupted stops retain it.
	busy := r.TransitionAt != 0 || r.OperationState == model.OperationRunning
	switch r.State {
	case model.RuntimeStateInstalling, model.RuntimeStateUpdating, model.RuntimeStateReinstalling:
		busy = true
		r.UpdateIncomplete = r.UpdateIncomplete || r.State == model.RuntimeStateUpdating
		r.State, r.ContainerAbsent = model.RuntimeStateNotInstalled, true
	case model.RuntimeStateStopping:
		busy = true
		r.State = model.RuntimeStateRunning
	case model.RuntimeStateStarting, model.RuntimeStateRestarting:
		busy = true
		r.State = model.RuntimeStateStopped
		// Retain an exited container only when it owns historical console output.
		r.ContainerAbsent = r.Logs == "" || r.ConsolePhase == model.LogInstallation
	}

	if busy {
		r.OperationState, r.Progress, r.Failure, r.ErrorCode = model.OperationInterrupted, "Interrupted", "operation interrupted by Spark restart", model.RuntimeOperationInterrupted
	} else if r.OperationID != "" && r.OperationState == "" {
		r.OperationState, r.Progress = model.OperationSucceeded, "Complete"
	}

	if r.ConsolePhase == "" && r.State != model.RuntimeStateRunning {
		switch r.Operation {
		case model.ServerActionInstall, model.ServerActionReinstall, model.ServerActionUpdate:
			r.ConsolePhase = model.LogInstallation
		}
	}

	if r.State == model.RuntimeStateStopped && r.ConsolePhase == model.LogInstallation {
		// Older rows defaulted ContainerAbsent to false even before the first
		// game start. Don't synthesize an empty game over its installer output.
		r.ContainerAbsent = true
	}
}

// Fresh fixtures have no previous execution cursor or interrupted operation.
func publishVolume(ctx context.Context, stage string, r runtimeRecord, at time.Time, defaults treePermissions) error {
	return publishVolumeHistory(ctx, stage, r, at, defaults, nil)
}

func publishVolumeHistory(ctx context.Context, stage string, r runtimeRecord, at time.Time, defaults treePermissions, previous *sparkruntime.ImportedLogWindow) error {
	node, err := nodePath(stage, r.SparkID, r.ServerID)
	if err != nil {
		return err
	}

	dir := filepath.Join(node, "runtime", r.ServerID)
	if r.Deployment.ServerID != "" {
		if err := saveDeployment(ctx, stage, r.SparkID, r.ServerID, model.Deployment(r.Deployment)); err != nil {
			return err
		}
	}

	installed := r.State == model.RuntimeStateStopped || r.State == model.RuntimeStateRunning
	if r.AppliedDiskMB == nil && installed {
		r.AppliedDiskMB = new(r.Deployment.Configuration.DiskMB)
	}

	if r.ActiveRevision == "" && r.State == model.RuntimeStateRunning {
		r.ActiveRevision = model.ContainerRevision(model.Deployment(r.Deployment))
	}

	files := legacyFiles(r)
	if files == nil && installed {
		// Even an empty installed volume needs its data root for the next start.
		files = fileTree{}
	}

	if err := writeTree(ctx, filepath.Join(dir, "data"), files, r.FileModes, defaults, at); err != nil {
		return err
	}

	s := model.RuntimeStatus{ServerID: r.ServerID, State: r.State, Operation: r.Operation, OperationID: r.OperationID, OperationState: r.OperationState, Progress: r.Progress, Error: r.Failure, ErrorCode: r.ErrorCode, UpdateIncomplete: r.UpdateIncomplete, VerifiedDiskMB: r.AppliedDiskMB, RunningResources: r.ActiveResources}

	s.LogObservation = r.LogObservation

	var history sparkruntime.ImportedLogWindow

	if r.Deployment.ServerID != "" {
		if err := seedHost(node, r, previous); err != nil {
			return err
		}

		if previous != nil {
			history = *previous
		}
	}

	if err := sparkruntime.ImportState(filepath.Join(node, "runtime"), s, installed, r.ActiveRevision, history); err != nil {
		return err
	}

	if (r.ConsolePhase == model.LogInstallation || r.State == model.RuntimeStateNotInstalled) && r.Logs != "" {
		return os.WriteFile(filepath.Join(dir, "installer.log"), []byte(r.Logs), 0600)
	}

	return nil
}

// SteamCMD's installed-build evidence now lives in the same appmanifest that
// the real Spark reads. An existing user-edited manifest takes precedence.
func legacyFiles(r runtimeRecord) fileTree {
	if r.SteamBuild != 0 && r.Deployment.Ember.Installer.IsSteamCMD() {
		id := r.Deployment.Ember.Installer.AppID

		name := fmt.Sprintf("steamapps/appmanifest_%d.acf", id)
		for key := range r.Files {
			if key == "steamapps" || key == name || strings.HasPrefix(key, name+"/") {
				return r.Files
			}
		}

		files := make(fileTree, len(r.Files)+1)
		maps.Copy(files, r.Files)
		files[name] = fmt.Sprintf("\"AppState\"\n{\n\"appid\" \"%d\"\n\"buildid\" \"%d\"\n}\n", id, r.SteamBuild)

		return files
	}

	return r.Files
}

func writeBackup(tx *gorm.DB, stage, dir, spark string, b backupRecord) error {
	data, err := backupArchive(b)
	if err != nil {
		return err
	}

	return writeCatalogBackup(tx, stage, dir, spark, b, data)
}

// Recompression can change the size of a map-backed archive. Local-only rows
// can follow the staged bytes; an attempted upload or a second copy cannot.
func writeCatalogBackup(tx *gorm.DB, stage, dir, spark string, b backupRecord, data []byte) error {
	var rows []database.Backup

	err := tx.Select("id, size, local, remote, store_id, version, digest").Where(
		"(server_id = ? AND name = ?) OR (server_id IS NULL AND local_store = ? AND local_key = ?)",
		b.ServerID, b.Name, "spark:"+spark, b.ServerID+"/"+b.Name,
	).Find(&rows).Error
	if err != nil {
		return err
	}

	size := int64(len(data))

	var digest string

	for _, row := range rows {
		if row.Digest != "" {
			if digest == "" {
				sum := sha256.Sum256(data)
				digest = hex.EncodeToString(sum[:])
			}

			if row.Digest != digest {
				return fmt.Errorf("backup %s/%s does not match catalog %s digest", b.ServerID, b.Name, row.ID)
			}
		}

		remote := row.Remote || row.StoreID != "" || row.Version != ""
		if remote && row.Digest == "" && b.Archive == nil {
			return fmt.Errorf("backup %s/%s cannot verify reconstructed bytes against remote catalog %s", b.ServerID, b.Name, row.ID)
		}

		if size != row.Size {
			if !row.Local || remote || row.Digest != "" {
				return fmt.Errorf("backup %s/%s does not match immutable catalog %s size", b.ServerID, b.Name, row.ID)
			}

			if err := tx.Model(&row).Update("size", size).Error; err != nil {
				return err
			}
		}
	}

	return writeBackupBytes(stage, dir, b, data)
}

func writeBackupBytes(stage, dir string, b backupRecord, data []byte) error {
	if !model.BackupName(b.Name) {
		return fmt.Errorf("invalid stored backup name %q", b.Name)
	}

	if b.Archive != nil && b.Size != 0 && int64(len(data)) != b.Size {
		return fmt.Errorf("size mismatch for backup %s/%s", b.ServerID, b.Name)
	}

	if b.Archive == nil {
		if err := indexLegacyBackup(stage, data, b.Files); err != nil {
			return err
		}
	}

	target := filepath.Join(dir, "backups")
	if err := os.MkdirAll(target, 0700); err != nil {
		return err
	}

	f, err := os.OpenFile(filepath.Join(target, b.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}

	_, err = f.Write(data)

	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}

	if !b.CreatedAt.IsZero() {
		return os.Chtimes(f.Name(), b.CreatedAt, b.CreatedAt)
	}

	return nil
}

func validateLegacyModes(modes map[string]uint32) error {
	for name, mode := range modes {
		if !gamepath.Valid(name, true) || mode&^0777 != 0 {
			return fmt.Errorf("invalid stored mode for %q", name)
		}
	}

	return nil
}

type treePermissions struct{ file, directory uint32 }

var (
	legacyPermissions  = treePermissions{0600, 0700}
	fixturePermissions = treePermissions{0644, 0755}
)

func (p treePermissions) mode(modes map[string]uint32, key string) uint32 {
	name, dir := strings.CutSuffix(key, "/")
	if mode, ok := modes[name]; ok {
		return mode
	}

	if dir {
		return p.directory
	}

	return p.file
}

// Validate every path before joining it. All parents are created inside an
// unpublished, private tree; imported modes (including 000) take effect only
// after the corresponding contents have been written and synchronized.
func writeTree(ctx context.Context, root string, files fileTree, modes map[string]uint32, defaults treePermissions, at time.Time) error {
	if err := validateLegacyModes(modes); err != nil {
		return err
	}

	if _, rootMode := modes["."]; files == nil && !rootMode {
		return nil
	}

	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}

	dirs := map[string]bool{".": true}

	for key, data := range files {
		if err := ctx.Err(); err != nil {
			return err
		}

		name, dir := strings.CutSuffix(key, "/")
		if !gamepath.Valid(name, false) {
			return fmt.Errorf("invalid stored game path %q", key)
		}

		if dir && data != "" {
			return errors.New("directory has stored file contents")
		}

		parent := filepath.Dir(name)
		if dir {
			parent = name
		}

		for p := parent; !dirs[p]; p = filepath.Dir(p) {
			dirs[p] = true
		}

		if err := os.MkdirAll(filepath.Join(root, parent), 0700); err != nil {
			return err
		}

		if dir {
			continue
		}

		f, err := os.OpenFile(filepath.Join(root, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}

		if _, err = io.WriteString(f, data); err == nil {
			err = os.Chtimes(f.Name(), at, at)
		}

		if err == nil {
			err = f.Chmod(fs.FileMode(defaults.mode(modes, key)) & 0777)
		}

		if err == nil {
			err = f.Sync()
		}

		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}

	delete(dirs, ".")
	names := slices.Sorted(maps.Keys(dirs))
	slices.Reverse(names)

	for _, name := range append(names, ".") {
		p := filepath.Join(root, name)

		f, err := os.Open(p)
		if err != nil {
			return err
		}

		err = os.Chtimes(p, at, at)
		if err == nil {
			err = f.Chmod(fs.FileMode(defaults.mode(modes, name+"/")) & 0777)
		}

		if err == nil {
			err = f.Sync()
		}

		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}

	return nil
}
