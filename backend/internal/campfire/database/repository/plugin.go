package repository

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

// PluginRepository shares the panel's serialized write transactions. No
// transaction or database lock survives a call into a guest or provider.
type PluginRepository struct {
	db *gorm.DB
}

// NewPluginRepository uses the same database as the event publisher.
func NewPluginRepository(db *gorm.DB) *PluginRepository {
	return &PluginRepository{db: db}
}

// PluginServer contains only the placement and configuration used by a guest snapshot.
type PluginServer struct {
	ID, Name, SparkID string
	CPULimit          float64
	MemoryMB, DiskMB  int64
	RestartPolicy     model.RestartPolicy
	GameIntegration   bool
}

// Server reads the invocation target without loading deployment data or associations.
func (r *PluginRepository) Server(ctx context.Context, id string) (PluginServer, error) {
	var server PluginServer

	err := r.db.WithContext(ctx).Model(&database.Server{}).
		Where("id = ? AND deletion_pending = ?", id, false).Take(&server).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return PluginServer{}, ErrServerNotFound
	}

	return server, err
}

func installation(row database.Plugin) plugins.Installation {
	servers := make([]string, len(row.Grants))
	for i, grant := range row.Grants {
		servers[i] = grant.ServerID
	}

	return plugins.Installation{
		Manifest: row.Manifest, Digest: row.Digest, State: row.State, Generation: row.Generation, ApprovedBy: row.ApprovedBy,
		PreviousManifest: row.PreviousManifest, PreviousDigest: row.PreviousDigest,
		ModuleDigest: row.ModuleDigest, PreviousModuleDigest: row.PreviousModuleDigest,
		Settings: row.Settings, Secrets: row.SecretRefs, ServerIDs: servers,
		Failures: row.Failures, Error: row.Error, UpdatedAt: row.UpdatedAt,
	}
}

func pluginRow(item plugins.Installation) database.Plugin {
	return database.Plugin{
		ID: item.Manifest.ID, Manifest: item.Manifest, Digest: item.Digest, ModuleDigest: item.ModuleDigest,
		State: item.State, Generation: item.Generation, ApprovedBy: item.ApprovedBy,
		Settings: item.Settings, SecretRefs: item.Secrets,
		Failures: item.Failures, Error: item.Error, UpdatedAt: item.UpdatedAt,
	}
}

func pluginManifestJSON(db *gorm.DB) string {
	if db.Name() == "postgres" {
		// JSONB rejects NUL even in unselected legacy subscription fields.
		// Encode literal backslashes first so a name containing the text
		// \u0000 survives. Only the read projection changes, not the package.
		return `replace(replace(plugins.manifest, $$\\$$, $$\u005c$$), $$\u0000$$, $$\ufffd$$)`
	}

	return "plugins.manifest"
}

func pluginHasUpdateURL(db *gorm.DB) string {
	return jsonText(db, pluginManifestJSON(db), "update_url") + " <> ''"
}

// List reads the inventory and grant counts in one snapshot without loading
// settings, secret references, full manifests or individual grants.
func (r *PluginRepository) List(ctx context.Context) ([]plugins.Summary, error) {
	db := r.db.WithContext(ctx)
	manifest := pluginManifestJSON(db)
	name := jsonText(db, manifest, "name")
	version := jsonText(db, manifest, "version")

	var items []plugins.Summary

	err := db.Model(&database.Plugin{}).Select(`id, generation AS revision, state, failures, updated_at, error,
		` + name + ` AS name, ` + version + ` AS version,
		` + pluginHasUpdateURL(db) + ` AS has_update_url,
		(SELECT COUNT(*) FROM plugin_grants g WHERE g.plugin_id = plugins.id) AS server_count`).
		Order("id").Find(&items).Error

	return items, err
}

func readPlugin(tx *gorm.DB, id string) (database.Plugin, error) {
	var row database.Plugin

	err := tx.Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = plugins.ErrNotFound
	}

	return row, err
}

// Get loads the installation and its configured servers in selection order.
func (r *PluginRepository) Get(ctx context.Context, id string) (plugins.Installation, error) {
	var row database.Plugin

	err := database.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		var err error

		row, err = readPlugin(withPluginScope(tx), id)

		return err
	})

	return installation(row), err
}

// Create reserves an installation slot and references a published module.
func (r *PluginRepository) Create(ctx context.Context, item plugins.Installation) error {
	if item.State != plugins.Installed || item.Generation == "" || item.Digest == "" || item.ModuleDigest == "" {
		return plugins.ErrInvalid
	}

	return r.commitPluginWrite(ctx, func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&database.Plugin{}).Count(&count).Error; err != nil {
			return err
		}

		if count >= 32 {
			return plugins.ErrConflict
		}

		row := pluginRow(item)
		if err := tx.Create(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return plugins.ErrConflict
			}

			return err
		}

		return savePluginScope(tx, row, item)
	})
}

// ErrPluginCommitUnknown means the database may have committed a plugin
// change even though the caller received no acknowledgement.
var ErrPluginCommitUnknown = errors.New("plugin commit outcome unknown")

func (r *PluginRepository) commitPluginWrite(ctx context.Context, write func(*gorm.DB) error) error {
	readyToCommit := false

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := write(tx); err != nil {
			return err
		}

		readyToCommit = true

		return nil
	})
	if err != nil && readyToCommit {
		return errors.Join(ErrPluginCommitUnknown, err)
	}

	return err
}

// TrackSecret must commit under the publication lock before the file is created.
func (r *PluginRepository) TrackSecret(ctx context.Context, ref string) error {
	return r.db.WithContext(ctx).Create(&database.PluginSecretCleanup{Ref: ref}).Error
}

// PendingSecrets waits for a potentially ambiguous commit to finish before
// deciding which files are safe to delete. The caller holds the publication lock.
func (r *PluginRepository) PendingSecrets(ctx context.Context) ([]string, error) {
	var refs []string

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return tx.Model(&database.PluginSecretCleanup{}).Pluck("ref", &refs).Error
	})

	return refs, err
}

// ForgetSecrets acknowledges only files successfully removed from disk.
func (r *PluginRepository) ForgetSecrets(ctx context.Context, refs []string) error {
	return r.db.WithContext(ctx).Where("ref IN ?", refs).Delete(&database.PluginSecretCleanup{}).Error
}

func switchPluginSecrets(tx *gorm.DB, old, next map[string]string) error {
	var published []string

	for key, ref := range next {
		if old[key] != ref {
			published = append(published, ref)
		}
	}

	if len(published) != 0 {
		if err := tx.Where("ref IN ?", published).Delete(&database.PluginSecretCleanup{}).Error; err != nil {
			return err
		}
	}

	var retired []database.PluginSecretCleanup

	for key, ref := range old {
		if next[key] != ref {
			retired = append(retired, database.PluginSecretCleanup{Ref: ref})
		}
	}

	if len(retired) == 0 {
		return nil
	}

	return tx.Create(&retired).Error
}

// Save returns the revoked lease, if any, so a local worker can be interrupted
// without cancelling work claimed after the commit.
func (r *PluginRepository) Save(ctx context.Context, item *plugins.Installation, expectedGeneration string) (string, error) {
	var revoked string

	err := r.commitPluginWrite(ctx, func(tx *gorm.DB) error {
		row := pluginRow(*item)

		current, err := readPlugin(withPluginScope(tx), row.ID)
		if err != nil {
			return err
		}

		if current.Generation != expectedGeneration {
			return plugins.ErrRevision
		}

		if row.Generation == "" || row.Generation == expectedGeneration {
			return plugins.ErrConflict
		}

		write := tx.Model(&row)
		live := current.State == plugins.Enabled && row.State == plugins.Enabled

		if row.Digest == current.Digest {
			if current.State == plugins.Enabled && row.State != plugins.Enabled && row.State != plugins.Disabled {
				return plugins.ErrConflict
			}

			// Lifecycle and configuration edits own neither package metadata
			// nor discovery results that may have changed since review.
			columns := []string{"generation", "approved_by", "state", "settings", "secret_refs", "failures", "error", "updated_at"}

			if item.UpdateChecks != nil {
				row.UpdateAutomatic = *item.UpdateChecks

				columns = append(columns, "update_automatic")
			}

			write = write.Select(columns)
		} else {
			if current.State == plugins.Enabled || row.State == plugins.Enabled || row.Digest == "" || row.ModuleDigest == "" {
				return plugins.ErrConflict
			}

			if row.Digest == current.PreviousDigest {
				row.Manifest, row.ModuleDigest = current.PreviousManifest, current.PreviousModuleDigest
			} else if !row.Manifest.Newer(current.Manifest) {
				return plugins.ErrInvalid
			}

			row.PreviousManifest, row.PreviousDigest, row.PreviousModuleDigest = current.Manifest, current.Digest, current.ModuleDigest
			// A replacement or rollback starts unchecked. Consent follows
			// only the exact URL in the package that will actually be used.
			row.UpdateAutomatic = current.UpdateAutomatic && row.Manifest.UpdateURL != "" && row.Manifest.UpdateURL == current.Manifest.UpdateURL
			write = write.Select("*").Omit("id", "Grants")
		}

		if live {
			// Deliveries can finish between review and save. A live edit must
			// neither reset the suspension counter nor overwrite a newer result.
			row.Failures, row.Error = current.Failures, current.Error
			item.Failures, item.Error = current.Failures, current.Error
		}

		if err := savePluginScope(tx, current, *item); err != nil {
			return err
		}

		if err := write.Updates(&row).Error; err != nil {
			return err
		}

		if current.State == plugins.Enabled {
			revoked, err = revokePlugin(tx, row.ID, time.Now().Unix(), live)
			if err != nil {
				return err
			}
		} else if err := revokePluginLogins(tx, row.ID); err != nil {
			return err
		}

		return switchPluginSecrets(tx, current.SecretRefs, item.Secrets)
	})
	if err != nil {
		return "", err
	}

	return revoked, nil
}

// Remove cascades to versions, grants, work and private storage.
func (r *PluginRepository) Remove(ctx context.Context, id, generation string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		row, err := readPlugin(tx.Select("generation", "state", "secret_refs"), id)
		if err != nil {
			return err
		}

		if row.Generation != generation {
			return plugins.ErrRevision
		}

		if row.State == plugins.Enabled {
			return plugins.ErrConflict
		}

		if err := switchPluginSecrets(tx, row.SecretRefs, nil); err != nil {
			return err
		}

		if err := tx.Where("plugin_id = ?", id).Delete(&database.Schedule{}).Error; err != nil {
			return err
		}

		if err := revokePluginLogins(tx, id); err != nil {
			return err
		}

		// Include earlier issuer/client bindings, not just the current manifest.
		prefix := pluginLoginPrefix(id)
		if err := tx.Where(pluginProviderScope, prefix, prefix).Delete(&database.UserIdentity{}).Error; err != nil {
			return err
		}

		return tx.Where("id = ?", id).Delete(&database.Plugin{}).Error
	})
}

// Activity checks retry eligibility against the same snapshot as the displayed attempts.
func (r *PluginRepository) Activity(ctx context.Context, id string, p pagination.Request) (pagination.Page[plugins.Run], error) {
	var page pagination.Page[plugins.Run]

	err := database.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		item, err := readPlugin(tx.Select("id", "state", "manifest"), id)
		if err != nil {
			return err
		}

		query := tx.Model(&database.PluginRun{}).Where("plugin_id = ?", id).Order("id DESC").
			Select(`id, revision, server_id, event_id, type, state, error, attempts, created_at, updated_at,
				notice_outcome, server_action, server_action_outcome, operation_id,
				operation_id <> '' AND EXISTS (
					SELECT 1 FROM schedule_runs r JOIN servers s ON s.id = r.server_id
					WHERE r.id = plugin_runs.operation_id AND r.server_id = plugin_runs.server_id
						AND s.deletion_pending = false
				) AS operation_available`)

		page, err = pagination.Read[plugins.Run](query, p)
		if err != nil {
			return err
		}

		return pluginRetryOptions(tx, item, page.Items)
	})

	return page, err
}

// Only load payloads for retryable failures on this page with a live grant.
// Neither the payload nor the grant token belongs in the public run model.
func pluginRetryOptions(tx *gorm.DB, item database.Plugin, runs []plugins.Run) error {
	var failed map[int64]*plugins.Run

	for i := range runs {
		run := &runs[i]
		if run.State != plugins.RunFailed {
			continue
		}

		if !retryablePluginFailure(run.State, run.Error) {
			run.RetryBlocked = run.Error
			continue
		}

		if item.State != plugins.Enabled {
			run.RetryBlocked = "plugin.enable_to_retry"
			continue
		}

		run.RetryBlocked = "plugin.stale_run"

		if failed == nil {
			failed = make(map[int64]*plugins.Run)
		}

		failed[run.ID] = run
	}

	if len(failed) == 0 {
		return nil
	}

	var rows []database.PluginRun
	if err := pluginRunGrants(tx).Select("plugin_runs.id, plugin_runs.server_id, plugin_runs.event_id, plugin_runs.type, plugin_runs.payload, plugin_runs.action_user_id, plugin_runs.schedule_run_id").
		Where("plugin_runs.id IN ?", slices.Collect(maps.Keys(failed))).Find(&rows).Error; err != nil || len(rows) == 0 {
		return err
	}

	active, err := activePluginRuns(tx, item.ID)
	if err != nil {
		return err
	}

	for _, row := range rows {
		if matchingPluginTrigger(row, item.Manifest) == nil {
			continue
		}

		run := failed[row.ID]
		if pluginQueueAtCapacity(active, directPluginAction(&row)) {
			run.RetryBlocked = "plugin.queue_full"
		} else {
			run.CanRetry, run.RetryBlocked = true, ""
		}
	}

	return nil
}

func activePluginRuns(tx *gorm.DB, id string) (int, error) {
	var active int64

	err := tx.Model(&database.PluginRun{}).Where("plugin_id = ? AND state IN ?", id, plugins.ActiveStates()).Count(&active).Error

	return int(active), err
}
