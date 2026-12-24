package cli

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/settings"
)

func TestCheckPlugin(t *testing.T) {
	clearPanelEnvironment(t)
	t.Setenv(settings.CampfireDisableLocalLogin.EnvironmentName, "bad")

	// The handler traps immediately if called. Validation must not execute it.
	const trap = "\x00asm\x01\x00\x00\x00\x01\x05\x01\x60\x00\x01\x7f\x03\x02\x01\x00\x05\x03\x01\x00\x01\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x00\x0a\x05\x01\x03\x00\x00\x0b"

	const manifest = `{"schema":1,"api_version":1,"id":"example.relay","version":"1.0.0","name":"Relay","permissions":["events.game"],"update_url":"https://updates.example.org/plugin"}`

	for _, tc := range []struct{ module, want string }{
		{trap, ""},
		{trap[:8], "plugin.wasm: check the WebAssembly ABI, import permissions and resource limits"},
	} {
		var buf bytes.Buffer

		z := zip.NewWriter(&buf)
		if err := z.AddFS(fstest.MapFS{
			"manifest.json": {Data: []byte(manifest)},
			"plugin.wasm":   {Data: []byte(tc.module)},
		}); err != nil {
			t.Fatal(err)
		}

		if err := z.Close(); err != nil {
			t.Fatal(err)
		}

		path := filepath.Join(t.TempDir(), "example.campfire-plugin")
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}

		if err := runWithoutPanel(t, "check-plugin", path); (err == nil) != (tc.want == "") || err != nil && err.Error() != tc.want {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}

func TestCheckPluginInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private.campfire-plugin")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(path, plugins.MaxPackageBytes+1); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "usage: campfire check-plugin FILE.campfire-plugin"},
		{[]string{path, path}, "usage: campfire check-plugin FILE.campfire-plugin"},
		{[]string{path + ".missing"}, "archive: cannot open plugin file"},
		{[]string{path}, "archive: limit the ZIP to 16 MiB"},
	} {
		if err := runWithoutPanel(t, append([]string{"check-plugin"}, tc.args...)...); err == nil || err.Error() != tc.want {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}
