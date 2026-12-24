//go:build pluginsdk

package runtime

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"testing"

	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/serverevents"
)

// make test-plugin-sdk builds the examples independently of the panel.
func examplePackage(t *testing.T, variable string) *handlerFixture {
	t.Helper()

	archive, err := os.ReadFile(os.Getenv(variable))
	if err != nil {
		t.Fatal(err)
	}

	f, err := parseHandler(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}

	return f
}

func TestBackupPackage(t *testing.T) {
	f := examplePackage(t, "CAMPFIRE_BACKUP_PACKAGE")
	f.allowPut = true
	trigger := &plugins.EventTrigger{Event: serverevents.Event{
		ID: "operation:42", ServerID: "oak", Category: serverevents.BackupEvents, Type: "backup.succeeded",
	}}

	if _, err := f.run(t.Context(), trigger); err != nil {
		t.Fatal(err)
	}

	if len(f.storage) != 1 || string(f.storage["last_backup"]) != trigger.Event.ID {
		t.Fatalf("unexpected backup record: %q", f.storage)
	}

	trigger.Event.Type = "backup.failed"
	if trigger.Matches(f.pkg.Manifest) {
		t.Fatal("failed backups would overwrite the last success")
	}
}

func TestClubPackage(t *testing.T) {
	f := examplePackage(t, "CAMPFIRE_CLUB_PACKAGE")
	f.allowNotify = true
	f.server = ServerInfo{ID: "oak", Name: "Oak Grove"}
	trigger := &plugins.ActionTrigger{ActionID: "invite", Server: f.server.ID, Mode: plugins.ActionManual, RunID: "abc"}

	effects, err := f.run(t.Context(), trigger)
	if err != nil || len(effects.notices) != 1 || effects.notices[0].Body != "Join the game on Oak Grove." {
		t.Fatal("club invitation did not identify the selected server", effects.notices, err)
	}
}

func TestDigestPackage(t *testing.T) {
	f := examplePackage(t, "CAMPFIRE_DIGEST_PACKAGE")
	f.allowGet, f.allowPut = true, true
	f.settings = map[string]string{"topic": "private", "token": "offline"}
	event := &plugins.EventTrigger{Event: serverevents.Event{
		ID: "operation:42", ServerID: "oak", Category: serverevents.BackupEvents, Type: "backup.succeeded",
	}}

	// Recording an event must work without permission to send at this point.
	effects, err := f.run(t.Context(), event)
	if err != nil || len(effects.lookups) != 0 || string(f.storage["oak"]) != event.Event.ID {
		t.Fatalf("recording backup: %q, lookups %v, err %v", f.storage, effects.lookups, err)
	}

	f.reply = fixtureReply{host: "ntfy.sh", status: http.StatusOK}

	for _, tc := range []struct {
		trigger plugins.ActionTrigger
		want    string
	}{
		{plugins.ActionTrigger{ActionID: "report", Server: "oak", Mode: plugins.ActionSchedule, RunID: "a", ScheduleID: "daily"}, "[oak] Last successful backup event: operation:42"},
		{plugins.ActionTrigger{ActionID: "report", Server: "ash", Mode: plugins.ActionManual, RunID: "b"}, "[ash] Last successful backup event: none observed"},
	} {
		effects, err := f.run(t.Context(), &tc.trigger)
		if err != nil || len(effects.requests) != 1 {
			t.Fatalf("%s: sent %d requests, err %v", tc.trigger.Mode, len(effects.requests), err)
		}

		req := effects.requests[0]
		if req.method != http.MethodPost || req.url != "https://ntfy.sh/private" || req.header.Get("Authorization") != "Bearer offline" {
			t.Errorf("unexpected request: %s %s", req.method, req.url)
		}

		if string(req.body) != tc.want {
			t.Errorf("%s: sent %q, want %q", tc.trigger.Mode, req.body, tc.want)
		}
	}
}

func TestTelegramPackage(t *testing.T) {
	f := examplePackage(t, "CAMPFIRE_TELEGRAM_PACKAGE")

	manifest := f.pkg.Manifest
	if !slices.Equal(manifest.Network.Hosts, []string{"api.telegram.org"}) {
		t.Fatalf("unexpected Telegram hosts: %v", manifest.Network.Hosts)
	}

	f.settings = map[string]string{"bot_token": "123:offline-ONLY", "chat_id": "@updates"}
	types := map[string]string{"bot_token": "secret", "chat_id": "string"}

	if len(manifest.Settings) != len(types) {
		t.Fatalf("unexpected Telegram settings: %+v", manifest.Settings)
	}

	for _, field := range manifest.Settings {
		if !field.Required || field.Type != types[field.Key] || !field.Accepts(f.settings[field.Key]) {
			t.Errorf("unexpected Telegram setting: %+v", field)
		}
	}

	trigger := &plugins.EventTrigger{Event: serverevents.Event{
		ID: "operation:1", ServerID: "oak", Category: serverevents.BackupEvents,
		Type: "backup.succeeded", Title: "Backup succeeded", Body: "Nightly",
	}}
	if !trigger.Matches(manifest) || !runtimeInvocation().Trigger.Matches(manifest) {
		t.Fatal("Telegram must receive both backup and power events")
	}

	// A manifest grant alone cannot enable networking in the fixture.
	effects, err := f.run(t.Context(), trigger)
	if !errors.Is(err, ErrFailed) || len(effects.lookups) != 0 || len(effects.requests) != 0 {
		t.Fatalf("unexpected offline result: %+v, err %v", effects, err)
	}

	f.reply = fixtureReply{host: "api.telegram.org", status: http.StatusOK}

	effects, err = f.run(t.Context(), trigger)
	if err != nil || len(effects.requests) != 1 {
		t.Fatalf("Telegram sent %d requests, execution error: %v", len(effects.requests), err)
	}

	req := effects.requests[0]
	if req.method != http.MethodPost || req.url != "https://api.telegram.org/bot123:offline-ONLY/sendMessage" {
		t.Errorf("unexpected request: %s %s", req.method, req.url)
	}

	if len(req.header) != 1 || req.header.Get("Content-Type") != "application/json" {
		t.Errorf("unexpected headers: %v", req.header)
	}

	var message struct {
		ChatID string `json:"chat_id"`
		Text   string `json:"text"`
	}

	if err := json.Unmarshal(req.body, &message); err != nil {
		t.Errorf("invalid Telegram JSON: %v", err)
	} else if message.ChatID != f.settings["chat_id"] || message.Text != "[oak] Backup succeeded\nNightly" {
		t.Errorf("unexpected message: %+v", message)
	}

	f.reply.status = http.StatusInternalServerError

	effects, err = f.run(t.Context(), trigger)
	if !errors.Is(err, ErrUnsafeRetry) || len(effects.requests) != 1 {
		t.Fatalf("ambiguous Telegram write: %d requests, err %v", len(effects.requests), err)
	}
}
