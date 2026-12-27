package themes

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
)

//go:embed builtins/*.json
var builtinFiles embed.FS

var builtinID = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Keep derived colors responsive to custom overrides of the underlying palette.
var builtinAliases = map[string]string{
	"on-fill":            "var(--bg)",
	"sidebar-background": "var(--sidebar-bg)",
	"button-background":  "var(--surface)",
}

func validBase(id string) bool {
	if !builtinID.MatchString(id) {
		return false
	}

	info, err := fs.Stat(builtinFiles, "builtins/"+id+".json")

	return err == nil && info.Mode().IsRegular()
}

type builtinManifest struct {
	Version      int               `json:"version"`
	Name         string            `json:"name"`
	ColorScheme  string            `json:"colorScheme"`
	SurfaceGrain *bool             `json:"surfaceGrain"`
	Tokens       map[string]string `json:"tokens"`
	Appearance   json.RawMessage   `json:"appearance,omitempty"`
}

// Builtin is a standalone stylesheet and its picker and first-paint metadata.
type Builtin struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Background string `json:"background"`
	CSS        string `json:"css"`
}

// CompileBuiltins validates all bundled manifests in filename order for the web build.
func CompileBuiltins() ([]Builtin, error) {
	files, err := builtinFiles.ReadDir("builtins")
	if err != nil {
		return nil, err
	}

	themes := make([]Builtin, 0, len(files))
	for _, file := range files {
		data, err := builtinFiles.ReadFile("builtins/" + file.Name())
		if err != nil {
			return nil, err
		}

		theme, err := compileBuiltin(strings.TrimSuffix(file.Name(), ".json"), data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name(), err)
		}

		themes = append(themes, theme)
	}

	return themes, nil
}

func compileBuiltin(id string, data []byte) (Builtin, error) {
	if !builtinID.MatchString(id) {
		return Builtin{}, errors.New("invalid built-in theme ID")
	}

	var m builtinManifest
	if err := decodeManifest(data, &m); err != nil {
		return Builtin{}, err
	}

	m.Name = strings.TrimSpace(m.Name)
	if !validHeader(m.Version, m.Name) {
		return Builtin{}, errors.New("expected version 1 and a display name")
	}

	if m.ColorScheme != "dark" && m.ColorScheme != "light" {
		return Builtin{}, errors.New("expected dark or light colorScheme")
	}

	if m.SurfaceGrain == nil {
		return Builtin{}, errors.New("expected surfaceGrain boolean")
	}

	if err := validateTokens(m.Tokens, builtinAliases); err != nil {
		return Builtin{}, err
	}

	for key := range requiredTokens {
		if _, ok := m.Tokens[key]; !ok {
			return Builtin{}, fmt.Errorf("missing theme token %q", key)
		}
	}

	if m.Appearance != nil {
		if err := compileAppearance(m.Appearance, m.Tokens); err != nil {
			return Builtin{}, err
		}
	}

	if !*m.SurfaceGrain {
		m.Tokens["surface-grain"] = "none"
	}

	var css strings.Builder
	fmt.Fprintf(&css, ":root[data-theme=\"%s\"] {\n  color-scheme: %s;\n", id, m.ColorScheme)

	for _, key := range slices.Sorted(maps.Keys(m.Tokens)) {
		fmt.Fprintf(&css, "  --%s: %s;\n", key, m.Tokens[key])
	}

	css.WriteString("}\n")

	return Builtin{ID: id, Name: m.Name, Background: m.Tokens["bg"], CSS: css.String()}, nil
}
