package service

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"time"

	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/utils"
)

const minWebhookSecretBytes = 32

// Packages cannot declare underscore-prefixed keys. Include these fields
// when editing configuration, never when resolving settings for a guest.
func configurationFields(m plugins.Manifest) []plugins.Setting {
	fields := slices.Clip(m.Settings)
	if m.HasWebhooks() {
		fields = append(fields, plugins.Setting{Key: plugins.WebhookSecretKey, Type: "secret", Required: true})
	}

	if m.AuthProvider != nil {
		fields = append(fields,
			plugins.Setting{Key: plugins.AuthClientIDKey, Type: "string", Required: true},
			plugins.Setting{Key: plugins.AuthClientSecretKey, Type: "secret"},
		)
	}

	return fields
}

// Storage and the guest read interface use text. Only the manifest determines
// whether a stored value such as "123" is a number or a string.
func publicSettings(item plugins.Installation) plugins.Settings {
	values := make(plugins.Settings, len(item.Settings))
	for _, field := range configurationFields(item.Manifest) {
		text, ok := item.Settings[field.Key]
		if !ok {
			continue
		}

		switch field.Type {
		case "string":
			values[field.Key] = text
		case "boolean":
			values[field.Key] = text == "true"
		case "integer":
			if n, err := strconv.ParseInt(text, 10, 64); err == nil {
				values[field.Key] = n
			}
		}
	}

	return values
}

func settingText(field plugins.Setting, value any, previous string) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, field.Type == "string" || field.Type == "secret"
	case bool:
		return strconv.FormatBool(v), field.Type == "boolean"
	case int64:
		if field.Type != "integer" {
			return "", false
		}

		// Keep existing spellings such as +007 on unrelated edits.
		if previous != "" {
			if n, err := strconv.ParseInt(previous, 10, 64); err == nil && v == n {
				return previous, true
			}
		}

		return strconv.FormatInt(v, 10), true
	}

	return "", false
}

// Configure replaces ordinary settings. Only an explicit empty secret clears
// an existing credential. Never persist a credential as a public setting.
func (s *PluginService) Configure(ctx context.Context, id, revision string, c plugins.Config) (plugins.View, error) {
	item, err := s.reviewed(ctx, id, revision)
	if err != nil {
		return plugins.View{}, err
	}

	if item.Digest != c.Digest {
		return plugins.View{}, plugins.ErrConflict
	}

	if c.Automatic != nil && item.Manifest.UpdateURL == "" {
		return plugins.View{}, plugins.ErrInvalid
	}

	fields := configurationFields(item.Manifest)
	if len(c.ServerIDs) > 256 || len(c.Settings) > len(fields) {
		return plugins.View{}, plugins.ErrInvalid
	}

	for i, server := range c.ServerIDs {
		if !utils.IsValidResourceID(server) || slices.Contains(c.ServerIDs[:i], server) {
			return plugins.View{}, plugins.ErrInvalid
		}
	}

	previous := item.Secrets
	previousSettings, previousServers := item.Settings, item.ServerIDs
	item.Settings = make(map[string]string)
	item.Secrets = make(map[string]string)
	item.ServerIDs = c.ServerIDs
	item.UpdateChecks = c.Automatic
	remaining := len(c.Settings)
	changesSecrets := false

	for _, field := range fields {
		raw, ok := c.Settings[field.Key]
		if !ok {
			if item.State == plugins.Enabled && field.Required && previous[field.Key] == "" {
				return plugins.View{}, plugins.ErrInvalid
			}

			if ref := previous[field.Key]; ref != "" {
				item.Secrets[field.Key] = ref
			}

			continue
		}

		remaining--

		value, valid := settingText(field, raw, previousSettings[field.Key])
		if !valid || (item.State == plugins.Enabled && field.Required && value == "") {
			return plugins.View{}, plugins.ErrInvalid
		}

		if field.Type == "secret" && (value != "" || previous[field.Key] != "") {
			changesSecrets = true
		}

		if value == "" {
			continue
		}

		if !field.Accepts(value) || (field.Key == plugins.WebhookSecretKey && len(value) < minWebhookSecretBytes) {
			return plugins.View{}, plugins.ErrInvalid
		}

		if field.Type != "secret" {
			item.Settings[field.Key] = value
		}
	}

	if remaining != 0 {
		return plugins.View{}, plugins.ErrInvalid
	}

	if !changesSecrets {
		// Consent does not affect execution. Keep the live generation, leases
		// and grant order when the form resubmits the same runtime settings.
		if c.Automatic != nil && maps.Equal(previousSettings, item.Settings) && sameGrant(previousServers, item.ServerIDs) {
			if _, err := s.store.SetUpdateChecks(ctx, id, revision, *c.Automatic); err != nil {
				return plugins.View{}, err
			}

			item.ServerIDs = previousServers

			return pluginView(item), nil
		}

		return s.save(ctx, item)
	}

	dir, err := s.modules.Lock()
	if err != nil {
		return plugins.View{}, err
	}
	defer s.releaseSecrets(dir)

	track := func(ref string) error { return s.store.TrackSecret(ctx, ref) }

	for _, field := range fields {
		secret, _ := c.Settings[field.Key].(string)
		if field.Type != "secret" || secret == "" {
			continue
		}

		ref, err := s.secrets.PutTracked(secret, track)
		if err != nil {
			return plugins.View{}, plugins.ErrUnavailable
		}

		item.Secrets[field.Key] = ref
	}

	return s.save(ctx, item)
}

func (s *PluginService) settingValue(item plugins.Installation, field plugins.Setting) (string, error) {
	var value string

	if field.Type == "secret" {
		if ref := item.Secrets[field.Key]; ref != "" {
			secret, err := s.secrets.Get(ref)
			if err != nil {
				return "", plugins.ErrUnavailable
			}

			value = secret
		}
	} else {
		value = item.Settings[field.Key]
	}

	if (field.Required || value != "") && !field.Accepts(value) {
		return "", plugins.ErrInvalid
	}

	return value, nil
}

// Guest input is restricted to declared settings, not installation fields.
func (s *PluginService) values(item plugins.Installation) (map[string]string, error) {
	values := make(map[string]string, len(item.Manifest.Settings))
	for _, field := range item.Manifest.Settings {
		value, err := s.settingValue(item, field)
		if err != nil {
			return nil, err
		}

		if value != "" {
			values[field.Key] = value
		}
	}

	return values, nil
}

// Rotation can retire an encrypted file between reading its reference and
// opening it. Only switch to a new snapshot if the credential references changed.
func (s *PluginService) invocationSettings(ctx context.Context, w plugins.Work) (plugins.Installation, map[string]string, error) {
	item, err := s.store.Invocation(ctx, w)

	for err == nil {
		values, readErr := s.values(item)
		if !errors.Is(readErr, plugins.ErrUnavailable) {
			return item, values, readErr
		}

		previous := item.Secrets

		item, err = s.store.Invocation(ctx, w)
		if err == nil && maps.Equal(previous, item.Secrets) {
			return plugins.Installation{}, nil, readErr
		}
	}

	return plugins.Installation{}, nil, err
}

// Hold the publication lock until the database has decided which references
// can be removed. Unacknowledged cleanup is safe to repeat after a restart.
func (s *PluginService) releaseSecrets(dir *os.File) {
	defer func() { _ = dir.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	refs, err := s.store.PendingSecrets(ctx)
	if err != nil {
		slog.Warn("could not load pending plugin credential cleanup")
		return
	}

	removed := refs[:0]
	for _, ref := range refs {
		if s.secrets.Delete(ref) == nil {
			removed = append(removed, ref)
		}
	}

	if len(removed) != len(refs) {
		slog.Warn("could not remove retired plugin credentials")
	}

	if len(removed) != 0 && s.store.ForgetSecrets(ctx, removed) != nil {
		slog.Warn("could not acknowledge plugin credential cleanup")
	}
}
