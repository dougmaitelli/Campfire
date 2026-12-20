package plugins_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"campfire/internal/campfire/integrations"
	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
)

func TestPluginPackageAdmission(t *testing.T) {
	const manifest = `{"schema":1,"id":"example.notify","name":"Notify","api_version":1,"version":"1.10.0","permissions":["events.game","http"],"network":{"hosts":["notify.example.org"]},"subscriptions":[{"category":"game","rules":[{"type":"joined","fields":{"team":"blue"}}]}]}`
	// (module (memory (export "memory") 1) (func (export "handle") (result i32) i32.const 0))
	const module = "\x00asm\x01\x00\x00\x00\x01\x05\x01\x60\x00\x01\x7f\x03\x02\x01\x00\x05\x03\x01\x00\x01\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x00\x0a\x06\x01\x04\x00\x41\x00\x0b"

	bundle := func(manifest, module, extra string) []byte {
		t.Helper()

		var buf bytes.Buffer

		z := zip.NewWriter(&buf)

		for _, entry := range [][2]string{{"manifest.json", manifest}, {"plugin.wasm", module}, {extra, "extra"}} {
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

	parse := func(data []byte) (plugins.Package, error) {
		return plugins.Parse(t.Context(), data, pluginruntime.ValidateModule)
	}

	p, err := parse(bundle(manifest, module, "LICENSE"))
	if err != nil || !p.Manifest.Newer(plugins.Manifest{ID: "example.notify", Version: "1.9.4"}) || p.Manifest.Newer(p.Manifest) {
		t.Fatal("version comparison", p.Manifest, err)
	}

	trigger := plugins.EventTrigger{Event: integrations.Event{Category: integrations.GameEvents, Type: "joined", Data: map[string]any{"team": "Blue"}}}
	if !trigger.Matches(p.Manifest) {
		t.Fatal("authorized event did not match")
	}

	trigger.Event.Data["team"] = "red"
	if trigger.Matches(p.Manifest) {
		t.Fatal("delivered to the wrong team")
	}

	boundary := "a.b-" + strings.Repeat("0", 60)
	match := plugins.EventTrigger{Event: integrations.Event{Category: integrations.GameEvents, Type: boundary, Data: map[string]any{boundary: "blue"}}}

	for _, selector := range []string{`"type":"` + boundary + `",`, `"type":"",`, ""} {
		filter := strings.NewReplacer(`"type":"joined",`, selector, "team", boundary).Replace(manifest)

		pkg, err := parse(bundle(filter, module, ""))
		if err != nil || !match.Matches(pkg.Manifest) {
			t.Errorf("64-byte field with selector %q did not match: %v", selector, err)
		}
	}

	// Host capabilities alone must not subscribe a plugin to every event.
	hostOnly := p.Manifest
	hostOnly.Permissions = []string{"http", "storage", "servers.read"}
	hostOnly.Subscriptions = nil

	if hostOnly.Valid() || trigger.Matches(hostOnly) {
		t.Fatal("host grants authorized an event without an event permission")
	}

	for _, extra := range []string{"plugin.wasm", "../manifest.json", "dir/config", "icon.png", "arbitrary.js"} {
		if _, err := parse(bundle(manifest, module, extra)); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted extra member %q", extra)
		}
	}

	for _, change := range [][2]string{
		{`"schema":1`, `"schema":1,"schema":1`}, {`"schema"`, `"SCHEMA"`}, {`"schema":1`, `"schema":1,"unknown":false`},
		{`"api_version":1`, `"api_version":2`}, {"example.notify", "../notify"}, {"1.10.0", "1.10.0-beta"},
		{"events.game", "events.power"}, {"events.game", "server.operate"}, {`"http"`, `"events.game"`},
		{"joined", boundary + "x"}, {"joined", "1joined"}, {"joined", ".joined"},
		{"team", boundary + "x"}, {"team", "1team"}, {"team", "_team"}, {"team", ""},
		{"notify.example.org", "*.example.org"}, {"notify.example.org", "127.0.0.1"}, {"notify.example.org", "user@host.test"},
		{"Notify", strings.Repeat("a", 64<<10)},
	} {
		data := bundle(strings.Replace(manifest, change[0], change[1], 1), module, "")
		if _, err := parse(data); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted invalid change to %q", change[0])
		}
	}

	if _, err := parse(bundle(manifest, module[:8], "")); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("accepted incomplete guest ABI")
	}
}
