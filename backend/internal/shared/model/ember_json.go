package model

import (
	"bytes"
	"encoding/json"

	"campfire/internal/shared/validation"
)

// Both spellings share a presence flag. Even null or an empty string is an
// explicit field, not permission to overwrite it with a second value.
type emberURLField struct {
	key     string
	value   *string
	present *bool
}

func (field emberURLField) UnmarshalJSON(data []byte) error {
	if *field.present {
		return validation.New("definition.duplicate_key", field.key)
	}

	*field.present = true

	return json.Unmarshal(data, field.value)
}

// UnmarshalJSON tolerates retired fields in persisted definitions and backups.
func (e *Ember) UnmarshalJSON(data []byte) error {
	return e.DecodeJSON(json.NewDecoder(bytes.NewReader(data)))
}

// DecodeJSON accepts both URL spellings using the caller's field policy.
// Native imports pass a strict decoder to reject unknown fields at every level.
func (e *Ember) DecodeJSON(decoder *json.Decoder) error {
	type wire Ember

	// Decode into the receiver so a partial document preserves omitted fields.
	art := emberURLField{"art_url", &e.ArtURL, new(bool)}
	update := emberURLField{"update_url", &e.UpdateURL, new(bool)}
	input := struct {
		*wire
		ArtURL          emberURLField `json:"art_url"`
		UpdateURL       emberURLField `json:"update_url"`
		LegacyArtURL    emberURLField `json:"artUrl"`
		LegacyUpdateURL emberURLField `json:"updateUrl"`
	}{(*wire)(e), art, update, art, update}

	return decoder.Decode(&input)
}

// Revisions depend on the original key order as well as the names. Override
// the prefix through the URLs and leave all later fields, including arbitrary
// image labels and config keys, to the ordinary Ember encoder.
type legacyEmber struct {
	ID          string `json:"id"`
	Revision    string `json:"revision,omitempty"`
	Schema      int    `json:"schema"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ArtURL      string `json:"artUrl,omitempty"`
	UpdateURL   string `json:"updateUrl,omitempty"`
	*Ember
}

func legacyEmberFields(e Ember) legacyEmber {
	fields := legacyEmber{e.ID, e.Revision, e.Schema, e.Name, e.Description, e.ArtURL, e.UpdateURL, &e}
	e.ArtURL, e.UpdateURL = "", ""

	return fields
}

// MarshalJSON keeps the server.backups.v4 command readable by older Sparks.
// Archives serialize BackupDefinition directly with the current Ember fields.
func (r RuntimeRequest) MarshalJSON() ([]byte, error) {
	type request RuntimeRequest

	d := r.BackupOptions.Definition
	if d == nil {
		return json.Marshal(request(r))
	}

	type definition struct {
		*BackupDefinition
		Ember legacyEmber `json:"ember"`
	}

	type options struct {
		*BackupOptions
		Definition definition `json:"definition"`
	}

	return json.Marshal(struct {
		*request
		BackupOptions options `json:"backup_options"`
	}{(*request)(&r), options{&r.BackupOptions, definition{d, legacyEmberFields(d.Ember)}}})
}
