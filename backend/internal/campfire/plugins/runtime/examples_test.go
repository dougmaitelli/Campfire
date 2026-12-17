//go:build pluginsdk

package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"testing"

	"campfire/internal/campfire/integrations"
	"campfire/internal/campfire/plugins"
)

// make test-plugin-sdk builds the examples independently of the panel.
func examplePackage(t *testing.T, variable string) plugins.Package {
	t.Helper()

	archive, err := os.ReadFile(os.Getenv(variable))
	if err != nil {
		t.Fatal(err)
	}

	pkg, err := plugins.Parse(t.Context(), archive, ValidateModule)
	if err != nil {
		t.Fatal(err)
	}

	return pkg
}

func TestBackupPackage(t *testing.T) {
	pkg := examplePackage(t, "CAMPFIRE_BACKUP_PACKAGE")
	trigger := &plugins.EventTrigger{Event: integrations.Event{
		ID: "operation:42", ServerID: "oak", Category: integrations.BackupEvents, Type: "backup.succeeded",
	}}

	var key, value string

	in := Invocation{
		Manifest: pkg.Manifest, Trigger: trigger,
		Put: func(k string, data []byte) error {
			key, value = k, string(data)
			return nil
		},
	}
	if err := Execute(t.Context(), pkg.Module, in); err != nil || key != "last_backup" || value != trigger.Event.ID {
		t.Fatalf("backup record: %q=%q, execution error: %v", key, value, err)
	}

	trigger.Event.Type = "backup.failed"
	if trigger.Matches(pkg.Manifest) {
		t.Fatal("failed backups would overwrite the last success")
	}
}

func TestTelegramPackage(t *testing.T) {
	pkg := examplePackage(t, "CAMPFIRE_TELEGRAM_PACKAGE")
	if !slices.Equal(pkg.Manifest.Network.Hosts, []string{"api.telegram.org"}) {
		t.Fatalf("unexpected Telegram hosts: %v", pkg.Manifest.Network.Hosts)
	}

	settings := map[string]string{"bot_token": "123:offline-ONLY", "chat_id": "@updates"}
	types := map[string]string{"bot_token": "secret", "chat_id": "string"}

	if len(pkg.Manifest.Settings) != len(types) {
		t.Fatalf("unexpected Telegram settings: %+v", pkg.Manifest.Settings)
	}

	for _, field := range pkg.Manifest.Settings {
		if !field.Required || field.Type != types[field.Key] || !field.Accepts(settings[field.Key]) {
			t.Errorf("unexpected Telegram setting: %+v", field)
		}
	}

	trigger := &plugins.EventTrigger{Event: integrations.Event{
		ID: "operation:1", ServerID: "oak", Category: integrations.BackupEvents,
		Type: "backup.succeeded", Title: "Backup succeeded", Body: "Nightly",
	}}
	if !trigger.Matches(pkg.Manifest) || !runtimeInvocation().Trigger.Matches(pkg.Manifest) {
		t.Fatal("Telegram must receive both backup and power events")
	}

	// Run the actual host imports, replacing only DNS and the transport.
	s := sandbox{Invocation: Invocation{
		Manifest: pkg.Manifest, Trigger: trigger, Settings: settings,
		BeforeSend: func() error { return nil },
	}}
	s.network.lookup = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host != "api.telegram.org." {
			t.Errorf("unexpected lookup: %s", host)
		}

		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}

	sends := 0
	s.network.send = func(req *http.Request, _ []netip.Addr) (*http.Response, error) {
		sends++

		if req.Method != http.MethodPost || req.URL.String() != "https://api.telegram.org/bot123:offline-ONLY/sendMessage" {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL)
		}

		if len(req.Header) != 1 || req.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected headers: %v", req.Header)
		}

		var message struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}

		if err := json.NewDecoder(req.Body).Decode(&message); err != nil {
			t.Errorf("invalid Telegram JSON: %v", err)
		} else if message.ChatID != settings["chat_id"] || message.Text != "[oak] Backup succeeded\nNightly" {
			t.Errorf("unexpected message: %+v", message)
		}

		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	}

	if err := s.run(t.Context(), pkg.Module, true); err != nil || sends != 1 {
		t.Fatalf("Telegram sent %d requests, execution error: %v", sends, err)
	}
}
