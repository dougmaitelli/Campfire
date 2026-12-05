package model

import (
	"bytes"
	"campfire/internal/shared/validation"
	"encoding/json"
)

// MarshalJSON preserves the existing serialized script installer (including an empty script)
// so existing deployments and Ember revisions do not change on upgrade.
func (i Installer) MarshalJSON() ([]byte, error) {
	if i.Type == "" && i.AppID == 0 && i.Platform == "" {
		return json.Marshal(struct {
			Image      string `json:"image"`
			Entrypoint string `json:"entrypoint"`
			Script     string `json:"script"`
		}{i.Image, i.Entrypoint, i.Script})
	}

	if i.IsSteamCMD() && i.Platform == "linux" {
		i.Platform = ""
	}

	type wire Installer

	return json.Marshal(wire(i))
}

// UnmarshalJSON rejects mixed representations even if an author supplied an empty script.
func (i *Installer) UnmarshalJSON(data []byte) error {
	type wire Installer

	var value wire

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&value); err != nil {
		return err
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}

	if _, present := fields["platform"]; present {
		if value.Type != "steamcmd" || (value.Platform != "linux" && value.Platform != "windows") {
			return validation.New("platform must be linux or windows and is only supported for SteamCMD")
		}

		// Preserve the historical Linux revision and wire representation.
		if value.Platform == "linux" {
			value.Platform = ""
		}
	}

	if value.Type == "steamcmd" {
		for _, field := range []string{"image", "entrypoint", "script"} {
			if _, present := fields[field]; present {
				return validation.New("SteamCMD requires a positive app_id and no custom image, entrypoint, or script")
			}
		}
	}

	*i = Installer(value)

	return nil
}

func (i Installer) validate() error {
	if i.IsSteamCMD() {
		if i.Platform != "" && i.Platform != "windows" && i.Platform != "linux" {
			return validation.New("platform must be linux or windows and is only supported for SteamCMD")
		}

		if i.AppID == 0 || i.Image != "" || i.Script != "" || i.Entrypoint != "" {
			return validation.New("SteamCMD requires a positive app_id and no custom image, entrypoint, or script")
		}

		return nil
	}

	if i.Platform != "" {
		return validation.New("platform must be linux or windows and is only supported for SteamCMD")
	}

	if i.Type != "" || i.AppID != 0 {
		return validation.New("unsupported installer type or unexpected app_id")
	}

	if err := Image(i.Image); err != nil {
		return err
	}

	switch i.Entrypoint {
	case "sh", "ash", "bash", "/bin/sh", "/bin/ash", "/bin/bash":
		return nil
	}

	return validation.New("installer entrypoint must be sh, bash, or ash")
}
