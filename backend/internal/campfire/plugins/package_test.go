package plugins_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
	"campfire/internal/campfire/serverevents"
)

// (module (memory (export "memory") 1) (func (export "handle") (result i32) i32.const 0))
const testModule = "\x00asm\x01\x00\x00\x00\x01\x05\x01\x60\x00\x01\x7f\x03\x02\x01\x00\x05\x03\x01\x00\x01\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x00\x0a\x06\x01\x04\x00\x41\x00\x0b"

func pluginArchive(t *testing.T, entries ...[2]string) []byte {
	t.Helper()

	var buf bytes.Buffer

	z := zip.NewWriter(&buf)

	for _, entry := range entries {
		if entry[0] == "" {
			continue
		}

		w, err := z.Create(entry[0])
		if err != nil {
			t.Fatal(err)
		}

		if _, err := io.WriteString(w, entry[1]); err != nil {
			t.Fatal(err)
		}
	}

	if err := z.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func TestPluginUpdateURL(t *testing.T) {
	const manifest = `{"schema":1,"api_version":1,"id":"example.relay","version":"1.0.0","name":"Relay","permissions":["events.game"],"update_url":`

	parse := func(address string) (plugins.Package, error) {
		t.Helper()
		data := pluginArchive(t, [2]string{"manifest.json", manifest + `"` + address + `"}`}, [2]string{"plugin.wasm", testModule})

		return plugins.Parse(t.Context(), data, pluginruntime.ValidateModule)
	}

	const address = "https://releases.example.org/latest/relay.campfire-plugin?channel=stable"

	p, err := parse(address)
	if err != nil || p.Manifest.UpdateURL != address || p.Manifest.Network.Allows("releases.example.org") {
		t.Fatal("update URL must survive admission without granting network access", p.Manifest, err)
	}

	for _, invalid := range []string{
		"/latest", "http://example.org/latest", "https://user:pass@example.org/latest",
		"https://127.0.0.1/latest", "https://app.localhost/latest", "https://example.org:8080/latest",
		"https://example.org/with space", "https://example.org/latest#fragment", "https://example.org/%zz",
		"https://example.org/\\u202elatest", "https://example.org/" + strings.Repeat("x", 2048),
	} {
		if _, err := parse(invalid); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted invalid update URL %q: %v", invalid, err)
		}
	}
}

func TestPluginPackageAdmission(t *testing.T) {
	const manifest = `{"schema":1,"id":"example.notify","name":"Notify","api_version":1,"version":"1.10.0","permissions":["events.game","http"],"network":{"hosts":["notify.example.org"]},"subscriptions":[{"category":"game","rules":[{"type":"joined","fields":{"team":"blue"}}]}]}`

	bundle := func(manifest, module, extra string) []byte {
		t.Helper()

		return pluginArchive(t, [2]string{"manifest.json", manifest}, [2]string{"plugin.wasm", module}, [2]string{extra, "extra"})
	}

	parse := func(data []byte) (plugins.Package, error) {
		return plugins.Parse(t.Context(), data, pluginruntime.ValidateModule)
	}

	p, err := parse(bundle(manifest, testModule, "LICENSE"))
	if err != nil || !p.Manifest.Newer(plugins.Manifest{ID: "example.notify", Version: "1.9.4"}) || p.Manifest.Newer(p.Manifest) {
		t.Fatal("version comparison", p.Manifest, err)
	}

	trigger := plugins.EventTrigger{Event: serverevents.Event{Category: serverevents.GameEvents, Type: "joined", Data: map[string]any{"team": "Blue"}}}
	if !trigger.Matches(p.Manifest) {
		t.Fatal("authorized event did not match")
	}

	trigger.Event.Data["team"] = "red"
	if trigger.Matches(p.Manifest) {
		t.Fatal("delivered to the wrong team")
	}

	boundary := "a.b-" + strings.Repeat("0", 60)
	match := plugins.EventTrigger{Event: serverevents.Event{Category: serverevents.GameEvents, Type: boundary, Data: map[string]any{boundary: "blue"}}}

	for _, selector := range []string{`"type":"` + boundary + `",`, `"type":"",`, ""} {
		filter := strings.NewReplacer(`"type":"joined",`, selector, "team", boundary).Replace(manifest)

		pkg, err := parse(bundle(filter, testModule, ""))
		if err != nil || !match.Matches(pkg.Manifest) {
			t.Errorf("64-byte field with selector %q did not match: %v", selector, err)
		}
	}

	literal := strings.Replace(manifest, "blue", `bl\\u0000ue`, 1)
	pkg, err := parse(bundle(literal, testModule, ""))
	trigger.Event.Data["team"] = `bl\u0000ue`

	if err != nil || !trigger.Matches(pkg.Manifest) {
		t.Fatalf("literal backslash in subscription did not match: %v", err)
	}

	// Host capabilities alone must not subscribe a plugin to every event.
	hostOnly := p.Manifest
	hostOnly.Permissions = []string{"http", "storage", "servers.read", "servers.metrics", "servers.game_state", "servers.settings", "servers.power", "servers.backup", "notifications.send"}
	hostOnly.Subscriptions = nil

	if hostOnly.Valid() || trigger.Matches(hostOnly) {
		t.Fatal("host grants authorized an event without an event permission")
	}

	const actionOnly = `{"schema":1,"id":"example.report","name":"Report","api_version":1,"version":"1.0.0","actions":[{"id":"report","name":"Send report","triggers":["manual"]}]}`

	actionPkg, err := parse(bundle(actionOnly, testModule, ""))
	if err != nil || actionPkg.Manifest.Permissions == nil || !actionPkg.Manifest.AllowsAction("report", plugins.ActionManual) || trigger.Matches(actionPkg.Manifest) {
		t.Fatalf("action-only admission: %+v, %v", actionPkg.Manifest, err)
	}

	withNotice := strings.Replace(actionOnly, `"actions"`, `"permissions":["notifications.send"],"actions"`, 1)
	if pkg, err := parse(bundle(withNotice, testModule, "")); err != nil || !pkg.Manifest.Allows(plugins.PermissionNotificationsSend) {
		t.Fatalf("notification action admission: %+v, %v", pkg.Manifest, err)
	}

	for _, field := range []string{`"scope":"all"`, `"server_id":"oak"`, `"suggested_cron":"0 8 * * *"`, `"triggers":["schedule"]`} {
		invalid := strings.Replace(actionOnly, `"id":"report"`, `"id":"report",`+field, 1)
		if _, err := parse(bundle(invalid, testModule, "")); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted invalid manual action field %s", field)
		}
	}

	for _, extra := range []string{"plugin.wasm", "../manifest.json", "dir/config", "icon.png", "arbitrary.js"} {
		if _, err := parse(bundle(manifest, testModule, extra)); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted extra member %q", extra)
		}
	}

	for _, change := range [][2]string{
		{`"schema":1`, `"schema":1,"schema":1`}, {`"schema"`, `"SCHEMA"`}, {`"schema":1`, `"schema":1,"unknown":false`},
		{`"api_version":1`, `"api_version":2`}, {"example.notify", "../notify"}, {"1.10.0", "1.10.0-beta"},
		{"events.game", "events.power"}, {"events.game", "server.operate"}, {`"http"`, `"events.game"`},
		{"joined", boundary + "x"}, {"joined", "1joined"}, {"joined", ".joined"},
		{"team", boundary + "x"}, {"team", "1team"}, {"team", "_team"}, {"team", ""},
		{"blue", `bl\u0000ue`},
		{"notify.example.org", "*.example.org"}, {"notify.example.org", "127.0.0.1"}, {"notify.example.org", "user@host.test"},
		{"Notify", strings.Repeat("a", 64<<10)},
	} {
		data := bundle(strings.Replace(manifest, change[0], change[1], 1), testModule, "")
		if _, err := parse(data); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted invalid change to %q", change[0])
		}
	}

	if _, err := parse(bundle(manifest, testModule[:8], "")); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("accepted incomplete guest ABI")
	}
}
