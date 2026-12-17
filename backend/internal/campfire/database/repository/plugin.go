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
	if err := withPluginScope(r.db.WithContext(ctx)).Order("id").Find(&rows).Error; err != nil {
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
	row, err := readPlugin(withPluginScope(r.db.WithContext(ctx)), id)
	return installation(row), err
}

// ModuleReferences waits for any in-flight commit before identifying live
// packages. A lost commit acknowledgement is not permission to delete a file.
func (r *PluginRepository) ModuleReferences(ctx context.Context) (map[string][2]string, error) {
	var rows []struct {
		ID, Digest, PreviousDigest string
	}

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		return tx.Model(&database.Plugin{}).Select("id", "digest", "previous_digest").Find(&rows).Error
	})
	if err != nil {
		return nil, err
	}

	live := make(map[string][2]string, len(rows))
	for _, row := range rows {
		live[row.ID] = [2]string{row.Digest, row.PreviousDigest}
	}

	return live, nil
}

// Create reserves an installation slot and references a published module.
func (r *PluginRepository) Create(ctx context.Context, item plugins.Installation) error {
	if item.State != "installed" || item.Generation == "" || item.Digest == "" || item.ModuleDigest == "" {
		return plugins.ErrInvalid
	}

	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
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

// ErrPluginCommitUnknown means the database may have committed new credential
// references even though the caller did not receive an acknowledgement.
var ErrPluginCommitUnknown = errors.New("plugin commit outcome unknown")

// Save returns the revoked lease, if any, so a local worker can be interrupted
// without cancelling work claimed after the commit.
func (r *PluginRepository) Save(ctx context.Context, item *plugins.Installation, expectedGeneration string) (string, error) {
	var revoked string

	readyToCommit := false

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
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

		readyToCommit = true

		return nil
	})
	if err != nil && readyToCommit {
		return "", errors.Join(ErrPluginCommitUnknown, err)
	}

	return revoked, err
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
		return plugins.ErrInvalid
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

// Keep work under uninterrupted grants, even if the server list was reordered.
// Once sending has started, cancellation cannot prove non-delivery.
func revokePlugin(tx *gorm.DB, id string, now int64, keepGranted bool) (string, error) {
	runs := tx.Model(&database.PluginRun{}).Where("plugin_id = ? AND state IN ?", id, []string{"pending", "running", "sending"})
	if keepGranted {
		runs = runs.Where(`NOT EXISTS (SELECT 1 FROM plugin_grants g WHERE g.plugin_id = plugin_runs.plugin_id
			AND g.server_id = plugin_runs.server_id AND g.token = plugin_runs.grant_token)`)
	}

	var active database.PluginRun
	if err := runs.Session(&gorm.Session{}).Select("lease").Where("lease <> ''").Limit(1).Find(&active).Error; err != nil {
		return "", err
	}

	err := runs.Updates(map[string]any{
		"state":   gorm.Expr("CASE WHEN state = 'sending' THEN 'uncertain' ELSE 'cancelled' END"),
		"payload": gorm.Expr("CASE WHEN state = 'sending' THEN payload ELSE NULL END"),
		"lease":   "", "next_attempt_at": 0, "updated_at": now,
	}).Error

	return active.Lease, err
}

// Remove cascades to versions, grants, work and private storage.
func (r *PluginRepository) Remove(ctx context.Context, id, generation string) error {
	result := r.db.WithContext(ctx).Where("id = ? AND generation = ? AND state <> ?", id, generation, "enabled").Delete(&database.Plugin{})
	if result.Error == nil && result.RowsAffected != 1 {
		return plugins.ErrConflict
	}

	return result.Error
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
