package service

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"campfire/internal/campfire/plugins"
)

// The same examples drive the administrator's package preview in the web tests.
func TestPluginSettingMigrations(t *testing.T) {
	data, err := os.ReadFile("testdata/plugin_migrations.json")
	if err != nil {
		t.Fatal(err)
	}

	var examples []struct {
		Name              string
		Before, After     plugins.Manifest
		Settings          map[string]string
		ConfiguredSecrets []string `json:"configured_secrets"`
		LostCredentials   []string `json:"lost_credentials"`
		LostSettings      []string `json:"lost_settings"`
	}
	if err := json.Unmarshal(data, &examples); err != nil {
		t.Fatal(err)
	}

	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			ctx := t.Context()
			activity, db, _, _ := activityFixture(t)
			s := NewPluginService(db.ORM(), t.TempDir(), activity.lifecycle)

			for _, m := range []*plugins.Manifest{&ex.Before, &ex.After} {
				m.Schema, m.APIVersion, m.ID, m.Name = 1, 1, "example.migration", "Migration"
			}

			ex.Before.Version, ex.After.Version = "1.0.0", "2.0.0"

			installed, err := s.Install(ctx, pluginBundle(t, ex.Before, 0))
			if err != nil {
				t.Fatal(err)
			}

			config := plugins.Config{Digest: installed.Digest, Settings: maps.Clone(ex.Settings)}
			for _, key := range ex.ConfiguredSecrets {
				config.Settings[key] = strings.Repeat("x", 32)
			}

			configured, err := s.Configure(ctx, ex.Before.ID, installed.Revision, config)
			if err != nil {
				t.Fatal(err)
			}

			if !maps.Equal(configured.Settings, ex.Settings) || !slices.Equal(configured.ConfiguredSecrets, ex.ConfiguredSecrets) {
				t.Fatal("host configuration differs from the preview input")
			}

			updated, err := s.Update(ctx, ex.Before.ID, configured.Revision, pluginBundle(t, ex.After, 0))
			if err != nil {
				t.Fatal(err)
			}

			lost := slices.Concat(ex.LostCredentials, ex.LostSettings)
			for _, key := range lost {
				delete(ex.Settings, key)
			}

			wantSecrets := slices.DeleteFunc(ex.ConfiguredSecrets, func(key string) bool { return slices.Contains(lost, key) })
			if !maps.Equal(updated.Settings, ex.Settings) || !slices.Equal(updated.ConfiguredSecrets, wantSecrets) {
				t.Errorf("retained settings %v, configured secrets %v; want settings %v, configured secrets %v",
					slices.Sorted(maps.Keys(updated.Settings)), updated.ConfiguredSecrets, slices.Sorted(maps.Keys(ex.Settings)), wantSecrets)
			}
		})
	}
}
