package themes

import (
	"encoding/json"
	"strings"
	"testing"
)

func testBase(t *testing.T) string {
	t.Helper()

	files, err := builtinFiles.ReadDir("builtins")
	if err != nil {
		t.Fatal(err)
	}

	return strings.TrimSuffix(files[0].Name(), ".json")
}

func builtinFixture() (map[string]any, map[string]string) {
	tokens := make(map[string]string, len(requiredTokens))
	for key := range requiredTokens {
		tokens[key] = "#102030"
	}

	tokens["border-width"] = "1px"
	tokens["corner-unit"] = "0px"
	tokens["focus-width"] = "2px"

	return map[string]any{
		"version": 1, "name": "Sundown", "colorScheme": "light", "surfaceGrain": false,
		"tokens": tokens,
	}, tokens
}

func encodeFixture(t *testing.T, manifest any) []byte {
	t.Helper()

	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func TestStandaloneBuiltin(t *testing.T) {
	manifest, tokens := builtinFixture()
	tokens["bg"] = "#fedcba"
	tokens["on-fill"] = "var(--bg)"
	tokens["sidebar-background"] = "var(--sidebar-bg)"
	tokens["button-background"] = "var(--surface)"
	manifest["appearance"] = json.RawMessage(`{"roles":{"control":{"radius":7}}}`)

	theme, err := compileBuiltin("sun-2", encodeFixture(t, manifest))
	if err != nil {
		t.Fatal(err)
	}

	if theme.ID != "sun-2" || theme.Name != "Sundown" || theme.Background != "#fedcba" {
		t.Fatalf("unexpected picker metadata: %+v", theme)
	}

	if !strings.HasPrefix(theme.CSS, ":root[data-theme=\"sun-2\"] {\n") || strings.Count(theme.CSS, "{") != 1 {
		t.Fatalf("expected a single scoped rule: %s", theme.CSS)
	}

	for key, value := range tokens {
		if !strings.Contains(theme.CSS, "--"+key+": "+value+";") {
			t.Errorf("missing declaration for %s", key)
		}
	}

	for _, declaration := range []string{"color-scheme: light;", "--surface-grain: none;", "--appearance-button-radius: 7px;"} {
		if !strings.Contains(theme.CSS, declaration) {
			t.Errorf("missing declaration %q", declaration)
		}
	}

	manifest["surfaceGrain"] = true
	manifest["colorScheme"] = "dark"

	theme, err = compileBuiltin("sun-2", encodeFixture(t, manifest))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(theme.CSS, "--surface-grain:") || !strings.Contains(theme.CSS, "color-scheme: dark;") {
		t.Fatal(theme.CSS)
	}
}

func TestBuiltinRequiresCompletePalette(t *testing.T) {
	manifest, tokens := builtinFixture()
	if _, err := compileBuiltin("sun", encodeFixture(t, manifest)); err != nil {
		t.Fatalf("optional backgrounds should not be required: %v", err)
	}

	for _, key := range []string{"bg", "on-fill", "popover-shadow", "ansi-blue", "ansi-bright-red", "border-width", "corner-unit", "focus-width"} {
		value := tokens[key]
		delete(tokens, key)

		if _, err := compileBuiltin("sun", encodeFixture(t, manifest)); err == nil {
			t.Errorf("accepted missing %s", key)
		}

		tokens[key] = value
	}
}

func TestInvalidBuiltin(t *testing.T) {
	manifest, _ := builtinFixture()
	valid := encodeFixture(t, manifest)

	for _, id := range []string{"", "Sun", "2-sun", "sun.set", "../sun", `sun"] {}`} {
		if _, err := compileBuiltin(id, valid); err == nil {
			t.Errorf("accepted ID %q", id)
		}
	}

	if _, err := compileBuiltin("sun", append(valid, '{', '}')); err == nil {
		t.Error("accepted trailing JSON")
	}

	delete(manifest, "surfaceGrain")

	if _, err := compileBuiltin("sun", encodeFixture(t, manifest)); err == nil {
		t.Error("accepted missing surfaceGrain")
	}

	for field, value := range map[string]any{
		"base": testBase(t), "id": "sun", "version": 2, "name": "  ", "colorScheme": "auto", "surfaceGrain": "false",
		"appearance": json.RawMessage(`{"roles":{"panel":{"radius":-1}}}`),
	} {
		manifest, _ := builtinFixture()
		manifest[field] = value

		if _, err := compileBuiltin("sun", encodeFixture(t, manifest)); err == nil {
			t.Errorf("accepted invalid field %s", field)
		}
	}

	for key, value := range map[string]string{
		"bg": "url(/bad)", "on-fill": "var(--text)", "button-background": "var(--bg)",
		"ansi-bright-red": "#123", "focus-width": "0px", "unknown": "#abcdef",
	} {
		manifest, tokens := builtinFixture()
		tokens[key] = value

		if _, err := compileBuiltin("sun", encodeFixture(t, manifest)); err == nil {
			t.Errorf("accepted invalid token %s", key)
		}
	}
}

func TestCustomThemesRejectBuiltinAliases(t *testing.T) {
	base := testBase(t)

	for key, value := range builtinAliases {
		var c Catalog

		m := Manifest{Version: 1, Name: "Sun", Base: base, Tokens: map[string]string{key: value}}
		if err := c.Register("sun.json", m); err == nil {
			t.Errorf("accepted %s alias for a custom theme", key)
		}
	}
}
