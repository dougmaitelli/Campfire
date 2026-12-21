package repository

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func validPluginKey(key string) bool {
	return key != "" && len(key) <= 128 && utf8.ValidString(key) && !strings.ContainsRune(key, 0)
}

// GetValue reads private data under the current lease, returning nil for a missing key.
func (r *PluginRepository) GetValue(ctx context.Context, w plugins.Work, key string) ([]byte, error) {
	if !validPluginKey(key) {
		return nil, plugins.ErrInvalid
	}

	var row database.PluginValue

	err := database.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := checkPluginCapability(tx, w, plugins.PermissionStorage); err != nil {
			return err
		}

		return tx.Select("value").Where("plugin_id = ? AND key = ?", w.PluginID, key).Limit(1).Find(&row).Error
	})

	return row.Value, err
}

// PutValue commits the change and its recovery fence together. An empty value
// deletes the key. A rejected write leaves the previous execution phase intact.
func (r *PluginRepository) PutValue(ctx context.Context, w plugins.Work, key string, v []byte) error {
	if !validPluginKey(key) || len(v) > 64<<10 {
		return plugins.ErrInvalid
	}

	err := r.commitPluginWrite(ctx, func(tx *gorm.DB) error {
		if err := markPluginWrite(tx, w, plugins.PermissionStorage); err != nil {
			return err
		}

		if len(v) == 0 {
			return tx.Where("plugin_id = ? AND key = ?", w.PluginID, key).Delete(&database.PluginValue{}).Error
		}

		// Excluding the replaced key keeps overwrites possible at either limit.
		var count, used int
		if err := tx.Model(&database.PluginValue{}).Select("COUNT(*), COALESCE(SUM(size), 0)").
			Where("plugin_id = ? AND key <> ?", w.PluginID, key).Row().Scan(&count, &used); err != nil {
			return err
		}

		if count >= 1024 || used+len(v) > 10<<20 {
			return plugins.ErrInvalid
		}

		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "plugin_id"}, {Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"size", "value"}),
		}).Create(&database.PluginValue{PluginID: w.PluginID, Key: key, Value: v, Size: len(v)}).Error
	})
	if errors.Is(err, ErrPluginCommitUnknown) {
		return plugins.ErrStorageCommitUnknown
	}

	return err
}
