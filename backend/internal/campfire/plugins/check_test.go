package plugins_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
)

func checkAdmission(t *testing.T, data []byte, want string) {
	t.Helper()

	_, public := plugins.Parse(t.Context(), data, pluginruntime.ValidateModule)
	diagnostic := plugins.Check(t.Context(), data, pluginruntime.ValidateModule)

	if want == "" {
		if public != nil || diagnostic != nil {
			t.Errorf("valid package rejected: Parse = %v, Check = %v", public, diagnostic)
		}

		return
	}

	if !errors.Is(public, plugins.ErrInvalid) || public.Error() != plugins.ErrInvalid.Error() || errors.Unwrap(public) != nil {
		t.Errorf("expected only generic rejection, got %v", public)
	}

	if diagnostic == nil || diagnostic.Error() != want {
		t.Errorf("Check = %v, want %q", diagnostic, want)
	}
}

const checkManifest = `{"schema":1,"api_version":1,"id":"example.relay","version":"1.0.0","name":"Relay","permissions":["events.game"]}`

func TestCheckManifest(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"valid", `}`, `,"update_url":"https://releases.example.org/latest?token=private"}`, ""},
		{"url before network", `}`, `,"update_url":"http://example.org/?token=private","network":{"hosts":["private.example.org"]}}`, "manifest.json.update_url: use an HTTPS URL with a lowercase DNS host, no credentials or fragment and only port 443"},
		{"http without hosts", `"events.game"`, `"events.game","http"`, "manifest.json.network.hosts: list at least one host or remove the http permission"},
		{"hosts without http", `}`, `,"network":{"hosts":["private.example.org"]}}`, "manifest.json.network.hosts: remove hosts or request the http permission"},
		{"duplicate host", `]}`, `,"http"],"network":{"hosts":["private.example.org","private.example.org"]}}`, "manifest.json.network.hosts[1]: remove duplicate host"},
		{"wildcard", `]}`, `,"http"],"network":{"hosts":["*.private.example.org"]}}`, "manifest.json.network.hosts[0]: use an exact lowercase DNS host, not an IP, wildcard or localhost"},
		{"permission before network", `"events.game"`, `"private","http"`, "manifest.json.permissions[0]: use a supported permission"},
		{"version", `1.0.0`, `private`, "manifest.json.version: use three decimal numbers separated by dots without leading zeros"},
		{"setting", `}`, `,"settings":[{"key":"private","type":"token"}]}`, "manifest.json.settings[0].type: use string, secret, boolean or integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := strings.Replace(checkManifest, tc.from, tc.to, 1)
			data := pluginArchive(t, [2]string{"manifest.json", manifest}, [2]string{"plugin.wasm", testModule})
			checkAdmission(t, data, tc.want)
		})
	}
}

func TestCheckArchive(t *testing.T) {
	manifest := [2]string{"manifest.json", checkManifest}
	module := [2]string{"plugin.wasm", testModule}

	checkAdmission(t, []byte("private"), "archive: provide a valid ZIP file")
	checkAdmission(t, pluginArchive(t, manifest), "archive: include manifest.json and plugin.wasm")
	checkAdmission(t, pluginArchive(t, manifest, module, module), "archive: remove duplicate files")
	checkAdmission(t, pluginArchive(t, manifest, module, [2]string{"private", "private"}), "archive: remove unrecognized files")
	checkAdmission(t, pluginArchive(t, manifest, [2]string{"plugin.wasm", "private"}), "plugin.wasm: check the WebAssembly ABI, import permissions and resource limits")
	checkAdmission(t, pluginArchive(t, manifest, module, [2]string{"icon.png", "private"}, [2]string{"LICENSE", "\xff"}), "LICENSE: use UTF-8 text")
	checkAdmission(t, pluginArchive(t, [2]string{"manifest.json", pageManifest}, module, [2]string{"ui/private.js", "private"}), "manifest.json.pages[0].entry: include the declared HTML file in the archive")

	for _, tc := range []struct{ raw, want string }{
		{`{"private":`, "manifest.json: use valid UTF-8 JSON"},
		{`{"private":1,"private":2}`, "manifest.json: use unique lowercase keys, no nulls and at most 12 levels of nesting"},
		{`{"private":true}`, "manifest.json: remove unknown fields and check value types"},
		{`{"schema":"private"}`, "manifest.json: remove unknown fields and check value types"},
	} {
		checkAdmission(t, pluginArchive(t, [2]string{"manifest.json", tc.raw}, module), tc.want)
	}
}

func TestCheckModuleBoundary(t *testing.T) {
	data := pluginArchive(t, [2]string{"manifest.json", checkManifest}, [2]string{"plugin.wasm", testModule})
	validate := func(context.Context, []byte, plugins.Manifest) error {
		return errors.New("private validator detail")
	}

	if err := plugins.Check(t.Context(), data, validate); err == nil || err.Error() != "plugin.wasm: check the WebAssembly ABI, import permissions and resource limits" {
		t.Errorf("unexpected validator diagnostic: %v", err)
	}

	if _, err := plugins.Parse(t.Context(), data, validate); !errors.Is(err, plugins.ErrInvalid) || err.Error() != plugins.ErrInvalid.Error() {
		t.Errorf("expected generic rejection, got %v", err)
	}

	if err := plugins.Check(t.Context(), data, nil); err == nil {
		t.Error("accepted a package without module validation")
	}
}
