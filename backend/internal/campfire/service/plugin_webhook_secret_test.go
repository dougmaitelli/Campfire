package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/secretstore"
)

func TestPluginWebhookSigningKeyLifecycle(t *testing.T) {
	activity, db, _, _ := activityFixture(t)
	ctx := t.Context()
	s := NewPluginService(db.ORM(), t.TempDir(), activity.deployment)
	m := plugins.Manifest{Schema: 1, APIVersion: 1, ID: "example.hook", Name: "Hook", Version: "1.0.0",
		Permissions: []string{}, Actions: []plugins.Action{{ID: "accept", Name: "Accept", Triggers: []plugins.ActionMode{plugins.ActionWebhook}}}}

	pkg, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	approval := plugins.Approval{Digest: pkg.Digest}
	if _, err := s.Enable(ctx, m.ID, pkg.Revision, approval); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("enabled without a key", err)
	}

	config := plugins.Config{Digest: pkg.Digest, ServerIDs: []string{"game"}, Settings: map[string]string{plugins.WebhookSecretKey: strings.Repeat("s", 31)}}
	if _, err := s.Configure(ctx, m.ID, pkg.Revision, config); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("accepted short signing key", err)
	}

	key := strings.Repeat("x", 32)
	config.Settings[plugins.WebhookSecretKey] = key

	configured, err := s.Configure(ctx, m.ID, pkg.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	public, err := json.Marshal(configured)
	if err != nil || bytes.Contains(public, []byte(key)) || len(configured.ConfiguredSecrets) != 1 || configured.ConfiguredSecrets[0] != plugins.WebhookSecretKey {
		t.Fatal("expected only a configured-key indicator", err)
	}

	item, err := s.store.Get(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}

	values, err := s.values(item)
	if err != nil || len(values) != 0 {
		t.Fatal("host signing key reached guest settings", err)
	}

	enabled, err := s.Enable(ctx, m.ID, configured.Revision, approval)
	if err != nil {
		t.Fatal(err)
	}

	config.Settings[plugins.WebhookSecretKey] = ""
	if _, err := s.Configure(ctx, m.ID, enabled.Revision, config); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("cleared an enabled webhook key", err)
	}

	config.Settings[plugins.WebhookSecretKey] = strings.Repeat("z", 32)

	rotated, err := s.Configure(ctx, m.ID, enabled.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.secrets.Get(item.Secrets[plugins.WebhookSecretKey]); !errors.Is(err, secretstore.ErrUnavailable) {
		t.Fatal("retired signing key retained", err)
	}

	disabled, err := s.Disable(ctx, m.ID, rotated.Revision)
	if err != nil {
		t.Fatal(err)
	}

	m.Version, m.Actions[0].Triggers = "1.1.0", []plugins.ActionMode{plugins.ActionManual}

	updated, err := s.Update(ctx, m.ID, disabled.Revision, pluginBundle(t, m, 0))
	if err != nil || len(updated.ConfiguredSecrets) != 0 {
		t.Fatal("signing credentials survived removal of webhook support", err)
	}
}
