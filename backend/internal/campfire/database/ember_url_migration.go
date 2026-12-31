package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// Work on the stored object, not Ember.AfterFind's schema and savedata
// projection. Only top-level metadata changes; nested keys are user data.
func migrateEmberURLs(tx *gorm.DB) error {
	var rows []struct {
		ID         string
		Definition string
	}

	return tx.Table("embers").Select("id", "definition").FindInBatches(&rows, 32, func(db *gorm.DB, _ int) error {
		for _, row := range rows {
			data, err := migrateEmberURLFields(row.Definition)
			if err != nil {
				return fmt.Errorf("migrate Ember %s: %w", row.ID, err)
			}

			if data == nil {
				continue
			}

			if err := db.Table("embers").Where("id = ?", row.ID).Update("definition", string(data)).Error; err != nil {
				return err
			}
		}

		return nil
	}).Error
}

// Read keys before inserting into the map so neither repeated keys nor
// conflicting aliases can silently discard a value during the upgrade.
func migrateEmberURLFields(source string) ([]byte, error) {
	decoder := json.NewDecoder(strings.NewReader(source))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("expected a definition object")
	}

	fields := make(map[string]json.RawMessage)
	changed := false

	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}

		key, ok := token.(string)
		if !ok {
			return nil, errors.New("expected a definition key")
		}

		// Match encoding/json's case-insensitive struct field lookup.
		switch {
		case strings.EqualFold(key, "artUrl"), strings.EqualFold(key, "art_url"):
			changed = changed || key != "art_url"
			key = "art_url"
		case strings.EqualFold(key, "updateUrl"), strings.EqualFold(key, "update_url"):
			changed = changed || key != "update_url"
			key = "update_url"
		}

		if _, duplicate := fields[key]; duplicate {
			return nil, fmt.Errorf("duplicate definition key %q", key)
		}

		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}

		fields[key] = value
	}

	if token, err := decoder.Token(); err != nil || token != json.Delim('}') || strings.TrimSpace(source[decoder.InputOffset():]) != "" {
		return nil, errors.New("invalid definition object")
	}

	if !changed {
		return nil, nil
	}

	return json.Marshal(fields)
}
