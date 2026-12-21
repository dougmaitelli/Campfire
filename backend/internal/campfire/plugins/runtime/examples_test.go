//go:build pluginsdk

package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"testing"

	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/serverevents"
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
	trigger := &plugins.EventTrigger{Event: serverevents.Event{
		ID: "operation:42", ServerID: "oak", Category: serverevents.BackupEvents, Type: "backup.succeeded",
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

func TestClubPackage(t *testing.T) {
	pkg := examplePackage(t, "CAMPFIRE_CLUB_PACKAGE")
	server := ServerInfo{ID: "oak", Name: "Oak Grove"}

	var notice plugins.Notice

	in := Invocation{
		Manifest: pkg.Manifest, Server: server,
		Trigger: &plugins.ActionTrigger{ActionID: "invite", Server: server.ID, Mode: plugins.ActionManual, RunID: "abc"},
		Notify:  func(n plugins.Notice) { notice = n },
	}
	if err := Execute(t.Context(), pkg.Module, in); err != nil || notice.Body != "Join the game on Oak Grove." {
		t.Fatal("club invitation did not identify the selected server", notice, err)
	}
}

func TestDigestPackage(t *testing.T) {
	pkg := examplePackage(t, "CAMPFIRE_DIGEST_PACKAGE")
	stored := make(map[string][]byte)
	in := Invocation{
		Manifest: pkg.Manifest,
		Trigger: &plugins.EventTrigger{Event: serverevents.Event{
			ID: "operation:42", ServerID: "oak", Category: serverevents.BackupEvents, Type: "backup.succeeded",
		}},
		Settings: map[string]string{"topic": "private", "token": "offline"},
		Put: func(key string, value []byte) error {
			stored[key] = slices.Clone(value)
			return nil
		},
		Get: func(key string) ([]byte, error) { return stored[key], nil },
	}
	// Recording an event must work without permission to send at this point.
	if err := Execute(t.Context(), pkg.Module, in); err != nil {
		t.Fatal(err)
	}

	in.BeforeSend = func() error { return nil }

	for _, tc := range []struct {
		trigger plugins.ActionTrigger
		want    string
	}{
		{plugins.ActionTrigger{ActionID: "report", Server: "oak", Mode: plugins.ActionSchedule, RunID: "a", ScheduleID: "daily"}, "[oak] Last successful backup event: operation:42"},
		{plugins.ActionTrigger{ActionID: "report", Server: "ash", Mode: plugins.ActionManual, RunID: "b"}, "[ash] Last successful backup event: none observed"},
	} {
		in.Trigger = &tc.trigger
		if !in.Trigger.Matches(in.Manifest) {
			t.Fatalf("digest does not accept %s", tc.trigger.Mode)
		}

		s := sandbox{Invocation: in}
		s.network.lookup = func(_ context.Context, _, host string) ([]netip.Addr, error) {
			if host != "ntfy.sh." {
				t.Errorf("unexpected lookup: %s", host)
			}

			return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
		}

		var sent string

		s.network.send = func(req *http.Request, _ []netip.Addr) (*http.Response, error) {
			if req.Method != http.MethodPost || req.URL.String() != "https://ntfy.sh/private" || req.Header.Get("Authorization") != "Bearer offline" {
				t.Errorf("unexpected request: %s %s", req.Method, req.URL)
			}

			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatal(err)
			}

			sent = string(body)

			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}

		if err := s.run(t.Context(), pkg.Module, true); err != nil || sent != tc.want {
			t.Fatalf("%s: sent %q, want %q, execution error: %v", tc.trigger.Mode, sent, tc.want, err)
		}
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

	trigger := &plugins.EventTrigger{Event: serverevents.Event{
		ID: "operation:1", ServerID: "oak", Category: serverevents.BackupEvents,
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
