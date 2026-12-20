package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

func installation(row database.Plugin) plugins.Installation {
	servers := make([]string, len(row.Grants))
	for i, grant := range row.Grants {
		servers[i] = grant.ServerID
	}

	return plugins.Installation{
		Manifest: row.Manifest, Digest: row.Digest, State: row.State, Generation: row.Generation,
		PreviousManifest: row.PreviousManifest, PreviousDigest: row.PreviousDigest,
		ModuleDigest: row.ModuleDigest, PreviousModuleDigest: row.PreviousModuleDigest,
		Settings: row.Settings, Secrets: row.SecretRefs, ServerIDs: servers,
		Failures: row.Failures, Error: row.Error, UpdatedAt: row.UpdatedAt,
	}
}

func pluginRow(item plugins.Installation) database.Plugin {
	return database.Plugin{
		ID: item.Manifest.ID, Manifest: item.Manifest, Digest: item.Digest, ModuleDigest: item.ModuleDigest,
		State: item.State, Generation: item.Generation,
		Settings: item.Settings, SecretRefs: item.Secrets,
		Failures: item.Failures, Error: item.Error, UpdatedAt: item.UpdatedAt,
	}
}

func withPluginScope(tx *gorm.DB) *gorm.DB {
	return tx.Preload("Grants", func(scope *gorm.DB) *gorm.DB {
		return scope.Order("position")
	})
}

// List returns the inventory and scopes without loading executable modules.
func (r *PluginRepository) List(ctx context.Context) ([]plugins.Installation, error) {
	var rows []database.Plugin

	if err := database.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return withPluginScope(tx).Order("id").Find(&rows).Error
	}); err != nil {
		return nil, err
	}

	items := make([]plugins.Installation, len(rows))
	for i, row := range rows {
		items[i] = installation(row)
	}

	return items, nil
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
	if item.State != "installed" || item.Generation == "" || item.Digest == "" || item.ModuleDigest == "" {
		return plugins.ErrInvalid
	}

	return r.commitInstallation(ctx, func(tx *gorm.DB) error {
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

// ErrPluginCommitUnknown means the database may have committed new module or
// credential references even though the caller received no acknowledgement.
var ErrPluginCommitUnknown = errors.New("plugin commit outcome unknown")

func (r *PluginRepository) commitInstallation(ctx context.Context, write func(*gorm.DB) error) error {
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

	err := r.commitInstallation(ctx, func(tx *gorm.DB) error {
		row := pluginRow(*item)

		current, err := readPlugin(withPluginScope(tx), row.ID)
		if err != nil {
			return err
		}

		if current.Generation != expectedGeneration || row.Generation == "" || row.Generation == expectedGeneration {
			return plugins.ErrConflict
		}

		live := current.State == "enabled" && row.State == "enabled"
		if row.Digest == current.Digest {
			if current.State == "enabled" && row.State != "enabled" && row.State != "disabled" {
				return plugins.ErrConflict
			}

			row.Manifest, row.ModuleDigest = current.Manifest, current.ModuleDigest
			row.PreviousManifest, row.PreviousDigest, row.PreviousModuleDigest = current.PreviousManifest, current.PreviousDigest, current.PreviousModuleDigest
		} else {
			if current.State == "enabled" || row.State == "enabled" || row.Digest == "" || row.ModuleDigest == "" {
				return plugins.ErrConflict
			}

			if row.Digest == current.PreviousDigest {
				row.Manifest, row.ModuleDigest = current.PreviousManifest, current.PreviousModuleDigest
			} else if !row.Manifest.Newer(current.Manifest) {
				return plugins.ErrInvalid
			}

			row.PreviousManifest, row.PreviousDigest, row.PreviousModuleDigest = current.Manifest, current.Digest, current.ModuleDigest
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

		if err := tx.Model(&row).Select("*").Omit("id", "Grants").Updates(&row).Error; err != nil {
			return err
		}

		if current.State == "enabled" {
			revoked, err = revokePlugin(tx, row.ID, time.Now().Unix(), live)
			if err != nil {
				return err
			}
		}

		return switchPluginSecrets(tx, current.SecretRefs, item.Secrets)
	})
	if err != nil {
		return "", err
	}

	return revoked, nil
}

func savePluginScope(tx *gorm.DB, current database.Plugin, item plugins.Installation) error {
	changed := !slices.EqualFunc(current.Grants, item.ServerIDs, func(grant database.PluginGrant, id string) bool {
		return grant.ServerID == id
	})
	if changed && (current.State == "enabled") != (item.State == "enabled") {
		return plugins.ErrConflict
	}

	if !changed && item.State != "enabled" {
		return nil
	}

	var count int64
	if err := tx.Model(&database.Server{}).Where("id IN ? AND deletion_pending = ?", item.ServerIDs, false).Count(&count).Error; err != nil {
		return err
	}

	if count != int64(len(item.ServerIDs)) {
		return plugins.ErrScope
	}

	if !changed {
		return nil
	}

	if err := tx.Where("plugin_id = ?", current.ID).Delete(&database.PluginGrant{}).Error; err != nil || count == 0 {
		return err
	}

	tokens := make(map[string]string, len(current.Grants))
	for _, grant := range current.Grants {
		tokens[grant.ServerID] = grant.Token
	}

	grants := make([]database.PluginGrant, len(item.ServerIDs))
	for i, server := range item.ServerIDs {
		token := tokens[server]
		if token == "" {
			token = rand.Text()
		}

		grants[i] = database.PluginGrant{PluginID: current.ID, ServerID: server, Token: token, Position: i}
	}

	return tx.Create(&grants).Error
}

// Revoke the scope before the destructive RPC. Returning only grants actually
// removed makes retries idempotent, including the final server deletion.
func revokeServerPlugins(tx *gorm.DB, server string) error {
	var grants []database.PluginGrant

	result := tx.Clauses(clause.Returning{Columns: []clause.Column{{Name: "plugin_id"}}}).
		Where("server_id = ?", server).Delete(&grants)
	if result.Error != nil || len(grants) == 0 {
		return result.Error
	}

	now := time.Now().Unix()

	for _, grant := range grants {
		if err := tx.Model(&database.Plugin{}).Where("id = ?", grant.PluginID).
			Updates(map[string]any{"generation": rand.Text(), "updated_at": now}).Error; err != nil {
			return err
		}
	}

	return cancelPluginRuns(revocablePluginRuns(tx).Where("server_id = ?", server), now)
}

func revocablePluginRuns(tx *gorm.DB) *gorm.DB {
	return tx.Model(&database.PluginRun{}).Where("state IN ?", []string{"pending", "running", "sending"})
}

// Keep work under uninterrupted grants, even if the server list was reordered.
// Once sending has started, cancellation cannot prove non-delivery.
func revokePlugin(tx *gorm.DB, id string, now int64, keepGranted bool) (string, error) {
	runs := revocablePluginRuns(tx).Where("plugin_id = ?", id)
	if keepGranted {
		runs = runs.Where(`NOT EXISTS (SELECT 1 FROM plugin_grants g WHERE g.plugin_id = plugin_runs.plugin_id
			AND g.server_id = plugin_runs.server_id AND g.token = plugin_runs.grant_token)`)
	}

	var active database.PluginRun
	if err := runs.Session(&gorm.Session{}).Select("lease").Where("lease <> ''").Limit(1).Find(&active).Error; err != nil {
		return "", err
	}

	return active.Lease, cancelPluginRuns(runs, now)
}

func cancelPluginRuns(runs *gorm.DB, now int64) error {
	return runs.Updates(map[string]any{
		"state":   gorm.Expr("CASE WHEN state = 'sending' THEN 'uncertain' ELSE 'cancelled' END"),
		"payload": gorm.Expr("CASE WHEN state = 'sending' THEN payload ELSE NULL END"),
		"lease":   "", "next_attempt_at": 0, "updated_at": now,
	}).Error
}

// Remove cascades to versions, grants, work and private storage.
func (r *PluginRepository) Remove(ctx context.Context, id, generation string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		row, err := readPlugin(tx.Select("generation", "state", "secret_refs"), id)
		if err != nil {
			return err
		}

		if row.Generation != generation || row.State == "enabled" {
			return plugins.ErrConflict
		}

		if err := switchPluginSecrets(tx, row.SecretRefs, nil); err != nil {
			return err
		}

		return tx.Where("id = ?", id).Delete(&database.Plugin{}).Error
	})
}

// Activity reports recent runs and whether their original grants still allow retry.
func (r *PluginRepository) Activity(ctx context.Context, id string, p pagination.Request) (pagination.Page[plugins.Run], error) {
	tx := r.db.WithContext(ctx)
	if _, err := readPlugin(tx.Select("id"), id); err != nil {
		return pagination.Page[plugins.Run]{}, err
	}

	query := tx.Model(&database.PluginRun{}).Where("plugin_id = ?", id).Order("id DESC").
		Select(`id, revision, server_id, event_id, type, state, error, attempts, created_at, updated_at,
			state = 'failed' AND EXISTS (
				SELECT 1 FROM plugins p JOIN plugin_grants g ON g.plugin_id = p.id
				JOIN servers s ON s.id = g.server_id
				WHERE p.id = plugin_runs.plugin_id AND p.state = 'enabled' AND p.digest = plugin_runs.digest
				AND g.server_id = plugin_runs.server_id AND g.token = plugin_runs.grant_token AND NOT s.deletion_pending
			) AS can_retry`)

	return pagination.Read[plugins.Run](query, p)
}
