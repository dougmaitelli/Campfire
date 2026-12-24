package plugins_test

import (
	"errors"
	"strings"
	"testing"

	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
)

const authManifest = `{"schema":1,"id":"example.login","name":"Example Login","api_version":1,"version":"1.0.0","permissions":["auth.provider"],"auth_provider":{"issuer":"https://login.example.org"}}`

func TestAuthProviderIssuer(t *testing.T) {
	bundle := func(issuer string) []byte {
		t.Helper()

		manifest := strings.Replace(authManifest, "https://login.example.org", issuer, 1)

		return pluginArchive(t, [2]string{"manifest.json", manifest}, [2]string{"plugin.wasm", testModule})
	}

	const issuer = "https://login.example.org/realms/Example_1-2.v3~test"

	p, err := plugins.Parse(t.Context(), bundle(issuer), pluginruntime.ValidateModule)
	if err != nil || p.Manifest.AuthProvider == nil || p.Manifest.AuthProvider.Issuer != issuer || p.Manifest.Network.Allows("login.example.org") {
		t.Fatal("expected exact issuer without guest network access", err)
	}

	checkAdmission(t, bundle("https://login-xn--a.example.org/xn--a"), "")

	longest := issuer + strings.Repeat("a", 2048-len(issuer+"/.well-known/openid-configuration"))
	checkAdmission(t, bundle(longest), "")

	for i, invalid := range []string{
		"", "login.example.org", "http://login.example.org", "HTTPS://login.example.org", "https://Login.example.org",
		"https://xn--a.example.org", "https://login.xn--bcher-kva.org", "https://login.xn--a",
		"https://user@login.example.org", "https://@login.example.org", "https://login.example.org:443", "https://login.example.org:",
		"https://login.example.org.", "https://localhost", "https://app.localhost", "https://127.0.0.1", "https://[::1]", "https://127.1", "https://0x7f.0x1",
		issuer + "/", issuer + "?", issuer + "?q=v", issuer + "#", issuer + "#fragment", issuer + "//realm", issuer + "/../realm", issuer + "/.",
		issuer + "/%2e%2E", issuer + "/%252e%252e", issuer + "/x%2Fy", issuer + `/x\\y`, issuer + "/with space", issuer + `/\u202etest`,
		longest + "a",
	} {
		if _, err := plugins.Parse(t.Context(), bundle(invalid), pluginruntime.ValidateModule); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted invalid issuer case %d", i)
		}
	}

	checkAdmission(t, bundle(issuer+"?q=v"), "manifest.json.auth_provider.issuer: use canonical HTTPS with a lowercase DNS host and optional unescaped path without a trailing slash")
}

func TestAuthProviderAdmission(t *testing.T) {
	bundle := func(manifest, module string) []byte {
		t.Helper()

		return pluginArchive(t, [2]string{"manifest.json", manifest}, [2]string{"plugin.wasm", module})
	}

	checkAdmission(t, bundle(authManifest, testModule), "")
	checkAdmission(t, bundle(authManifest, testModule[:8]), "plugin.wasm: check the WebAssembly ABI, import permissions and resource limits")

	mixed := strings.Replace(authManifest, `"auth.provider"`, `"auth.provider","events.game"`, 1)
	checkAdmission(t, bundle(mixed, testModule), "")

	pages := strings.Replace(pageManifest, `"ui.pages"]`, `"ui.pages","servers.read","auth.provider"],"auth_provider":{"issuer":"https://login.example.org"}`, 1)
	checkAdmission(t, pluginArchive(t, [2]string{"manifest.json", pages}, [2]string{"plugin.wasm", testModule}, [2]string{pageEntry, "<main>Map</main>"}), "")

	for i, invalid := range []string{
		strings.Replace(mixed, `"auth.provider",`, "", 1),
		strings.Replace(checkManifest, `"events.game"`, `"events.game","auth.provider"`, 1),
		strings.Replace(authManifest, `"auth.provider"`, `"auth.provider","auth.provider"`, 1),
		strings.Replace(authManifest, `"auth.provider"`, `"auth.provider","storage"`, 1),
		strings.Replace(authManifest, `"auth_provider"`, `"settings":[{"key":"unused","type":"string"}],"auth_provider"`, 1),
		strings.Replace(mixed, `"issuer"`, `"label":"Other","issuer"`, 1),
		strings.Replace(mixed, `"issuer"`, `"client_secret":"unused","issuer"`, 1),
		strings.Replace(mixed, `"auth_provider"`, `"settings":[{"key":"_auth_client_id","type":"string"}],"auth_provider"`, 1),
		strings.Replace(mixed, `"auth_provider"`, `"settings":[{"key":"_auth_client_secret","type":"secret"}],"auth_provider"`, 1),
	} {
		if _, err := plugins.Parse(t.Context(), bundle(invalid, testModule), pluginruntime.ValidateModule); !errors.Is(err, plugins.ErrInvalid) {
			t.Errorf("accepted invalid provider declaration case %d", i)
		}
	}
}
