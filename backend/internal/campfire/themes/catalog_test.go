package themes

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDirectoryIsolatesBadFiles(t *testing.T) {
	dir := t.TempDir()
	put := func(name, data string) {
		t.Helper()

		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}

	good := string(encodeFixture(t, Manifest{
		Version: 1, Name: "Winter", Base: testBase(t),
		Tokens: map[string]string{"ansi-blue": "#abcdef", "corner-unit": "1.25px"},
	}))
	put("winter.json", good)
	put("z.json", good)
	put("broken.json", "{")
	put("huge.json", strings.Repeat(" ", maxManifestBytes+1)+good)
	put("extra.json", good+"{}")
	put("unknown.json", strings.Replace(good, "\"version\"", "\"id\":1,\"version\"", 1))

	if err := os.Symlink(filepath.Join(dir, "winter.json"), filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}

	entries := LoadDirectory(dir).Entries()
	if len(entries) != 2 || entries[0].File != "winter.json" || entries[1].File != "z.json" || entries[0].Tokens["ansi-blue"] != "#abcdef" {
		t.Fatal(entries)
	}

	if len(LoadDirectory(filepath.Join(dir, "missing")).Entries()) != 0 {
		t.Fatal("unexpected themes")
	}
}
func TestDirectoryBudgetCountsNonThemeFiles(t *testing.T) {
	dir := t.TempDir()
	valid := encodeFixture(t, Manifest{Version: 1, Name: "Valid", Base: testBase(t), Tokens: map[string]string{}})

	if err := os.WriteFile(filepath.Join(dir, "ok.json"), valid, 0600); err != nil {
		t.Fatal(err)
	}

	for i := range maxDirectoryEntries - 1 {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}

	if len(LoadDirectory(dir).Entries()) != 1 {
		t.Fatal("directory at limit rejected")
	}

	if err := os.Mkdir(filepath.Join(dir, "extra"), 0700); err != nil {
		t.Fatal(err)
	}

	if len(LoadDirectory(dir).Entries()) != 0 {
		t.Fatal("oversized directory partially loaded")
	}
}

func TestBuiltinBases(t *testing.T) {
	builtins, err := CompileBuiltins()
	if err != nil {
		t.Fatal(err)
	}

	var c Catalog
	for _, theme := range builtins {
		if err := c.Register(theme.ID+".json", Manifest{Version: 1, Name: "Variant", Base: theme.ID, Tokens: map[string]string{}}); err != nil {
			t.Fatal(theme.ID, err)
		}
	}
}

func TestFocusWidthCannotHideFocus(t *testing.T) {
	base := testBase(t)

	for _, value := range []string{"0px", "1.99px", "2px", "3.75px", "4px", "4.01px"} {
		var c Catalog

		err := c.Register("test.json", Manifest{Version: 1, Name: "Test", Base: base, Tokens: map[string]string{"corner-unit": "0px", "border-width": "0px", "focus-width": value}})

		wantValid := value == "2px" || value == "3.75px" || value == "4px"
		if (err == nil) != wantValid {
			t.Errorf("width %s: %v", value, err)
		}
	}
}

func TestBackgroundTokens(t *testing.T) {
	base := testBase(t)

	for value, valid := range map[string]bool{
		"#313244":   true,
		"#334455aa": true,
		"none":      false,
		"linear-gradient(359deg, #a12345, #00ABCDef)":                    true,
		"radial-gradient(ellipse at bottom right, #004422ff, #00442200)": true,
		"linear-gradient(360deg, #eeeeee, #ffffff)":                      false,
		"linear-gradient(45deg, var(--text), #ffffff)":                   false,
		"none, url(https://example.org/image)":                           false,
		"radial-gradient(ellipse at top left, #123, #abcdef)":            false,
	} {
		for _, key := range []string{"sidebar-background", "button-background"} {
			var c Catalog

			err := c.Register("test.json", Manifest{Version: 1, Name: "Test", Base: base, Tokens: map[string]string{key: value}})
			if (err == nil) != valid {
				t.Errorf("%s %q: %v", key, value, err)
			}
		}
	}
}

func TestRegisterValidatesEverySource(t *testing.T) {
	var c Catalog

	valid := testBase(t)
	m := Manifest{Version: 1, Name: "Winter", Base: valid, Tokens: map[string]string{}}

	if err := c.Register("winter.json", m); err != nil {
		t.Fatal(err)
	}

	if c.Register("winter.json", m) == nil || c.Register("../other.json", m) == nil {
		t.Fatal("invalid key accepted")
	}

	for k, v := range map[string]string{"bg": "url(/x)", "border-width": "100px", "ansi-gold": "#ffffff", "surface-grain": "#ffffff", "unknown": "#ffffff"} {
		m.Tokens = map[string]string{k: v}
		if c.Register("bad.json", m) == nil {
			t.Fatal(k)
		}
	}

	m.Tokens = map[string]string{}

	for _, base := range []string{"", "unregistered-theme", valid + ".json", "../" + valid} {
		m.Base = base
		if c.Register("bad.json", m) == nil {
			t.Fatalf("accepted non-built-in base %q", base)
		}
	}

	m.Base = valid

	m.Version = 2
	if c.Register("v2.json", m) == nil {
		t.Fatal("unsupported version")
	}
}
