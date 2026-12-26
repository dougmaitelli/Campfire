package repository

import (
	"context"
	"errors"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PluginUpdateSource binds a check to one installation, not just a package ID.
type PluginUpdateSource struct {
	plugins.UpdateStatus
	Manifest        plugins.Manifest `gorm:"serializer:json"`
	InstalledDigest string
}

const pluginUpdateProjection = `id, generation AS revision, update_automatic AS automatic,
	update_checked_at AS checked_at, update_available AS available, update_version AS version,
	update_digest AS digest, update_error AS error`

// ListUpdates includes every installation with a source, regardless of state or consent.
func (r *PluginRepository) ListUpdates(ctx context.Context) ([]plugins.UpdateStatus, error) {
	db := r.db.WithContext(ctx)

	var items []plugins.UpdateStatus

	err := db.Model(&database.Plugin{}).Select(pluginUpdateProjection).
		Where(pluginHasUpdateURL(db)).Order("id").Find(&items).Error

	return items, err
}

func readPluginUpdateSource(tx *gorm.DB, id string) (PluginUpdateSource, error) {
	var source PluginUpdateSource

	err := tx.Model(&database.Plugin{}).Select(pluginUpdateProjection+", manifest, digest AS installed_digest").
		Where("id = ?", id).Take(&source).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return PluginUpdateSource{}, plugins.ErrNotFound
	}

	if err == nil && source.Manifest.UpdateURL == "" {
		return PluginUpdateSource{}, plugins.ErrInvalid
	}

	return source, err
}

// UpdateSource takes a snapshot without holding a transaction during the download.
func (r *PluginRepository) UpdateSource(ctx context.Context, id string) (PluginUpdateSource, error) {
	return readPluginUpdateSource(r.db.WithContext(ctx), id)
}

// SaveUpdate replaces only the last result. Consent may have changed during
// the fetch, and a reinstall of identical bytes still has a new generation.
func (r *PluginRepository) SaveUpdate(ctx context.Context, source PluginUpdateSource) (plugins.UpdateStatus, error) {
	var row database.Plugin

	result := r.db.WithContext(ctx).Model(&row).
		Clauses(clause.Returning{Columns: []clause.Column{{Name: "update_automatic"}}}).
		Where("id = ? AND generation = ? AND digest = ?", source.ID, source.Revision, source.InstalledDigest).
		UpdateColumns(map[string]any{
			"update_checked_at": source.CheckedAt, "update_available": source.Available,
			"update_version": source.Version, "update_digest": source.Digest, "update_error": source.Error,
		})
	if result.Error != nil {
		return plugins.UpdateStatus{}, result.Error
	}

	if result.RowsAffected != 1 {
		return plugins.UpdateStatus{}, plugins.ErrRevision
	}

	source.Automatic = row.UpdateAutomatic

	return source.UpdateStatus, nil
}

// SetUpdateChecks changes only consent for the source reviewed by the administrator.
func (r *PluginRepository) SetUpdateChecks(ctx context.Context, id, revision string, automatic bool) (plugins.UpdateStatus, error) {
	var status plugins.UpdateStatus

	err := database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		source, err := readPluginUpdateSource(tx, id)
		if err != nil {
			return err
		}

		if source.Revision != revision {
			return plugins.ErrRevision
		}

		status = source.UpdateStatus
		if status.Automatic == automatic {
			return nil
		}

		status.Automatic = automatic

		return tx.Model(&database.Plugin{}).Where("id = ?", id).UpdateColumn("update_automatic", automatic).Error
	})

	return status, err
}
