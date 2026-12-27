// Package themes collects validated theme manifests independently of their source.
package themes

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Manifest is an operator-supplied theme definition, with no persistent identifier.
type Manifest struct {
	Version    int               `json:"version"`
	Name       string            `json:"name"`
	Base       string            `json:"base"`
	Tokens     map[string]string `json:"tokens"`
	Appearance json.RawMessage   `json:"appearance,omitempty"`
}

// Entry adds the source filename used by the picker.
type Entry struct {
	File string `json:"file"`
	Manifest
}

// Catalog is populated at startup and read-only once published.
type Catalog struct{ entries []Entry }

const maxEntries = 128

const hexColor = `#(?:[a-fA-F0-9]{6}|[a-fA-F0-9]{8})`

var color = regexp.MustCompile(`^` + hexColor + `$`)

// Permit one two-color image, never arbitrary CSS or resource references.
var gradient = regexp.MustCompile(`^(?:(?:linear-gradient\((?:0|[1-9][0-9]?|[12][0-9]{2}|3[0-5][0-9])deg|radial-gradient\(ellipse at (?:top|bottom) (?:left|right)), *` + hexColor + `, *` + hexColor + `\))$`)
var dimension = regexp.MustCompile(`^(?:[0-3](?:\.[0-9]{1,2})?|4(?:\.0{1,2})?)px$`)

// Keep keyboard focus visible even for themes with square corners and no border.
var focusWidth = regexp.MustCompile(`^(?:[2-3](?:\.[0-9]{1,2})?|4(?:\.0{1,2})?)px$`)

// Built-ins must define every token here; custom themes may override any subset.
var requiredTokens = func() map[string]*regexp.Regexp {
	patterns := map[string]*regexp.Regexp{
		"corner-unit":  dimension,
		"border-width": dimension,
		"focus-width":  focusWidth,
	}

	for _, key := range strings.Fields(`
		bg console-bg console-selection sidebar-bg surface border border-strong text muted accent secondary
		surface-hover accent-subtle accent-border accent-hover control-bg ember-glow surface-highlight
		control-highlight control-shade control-rim danger-accent warning-accent danger danger-border
		danger-surface success success-border success-surface pending warning warning-border warning-surface
		attention attention-border attention-surface critical critical-border critical-surface error hover-mix
		on-fill sidebar-shadow disabled-shade button-shade button-shadow inset-shadow card-shadow pressed-shadow
		control-shadow panel-shadow switch-shadow icon-shadow icon-highlight disabled-highlight popover-shadow
		dialog-shadow backdrop
	`) {
		patterns[key] = color
	}

	for _, name := range strings.Fields("black red green yellow blue magenta cyan white") {
		patterns["ansi-"+name] = color
		patterns["ansi-bright-"+name] = color
	}

	return patterns
}()

func validBackground(value string) bool {
	return len(value) <= 256 && (color.MatchString(value) || gradient.MatchString(value))
}

func validHeader(version int, name string) bool {
	return version == 1 && name != "" && utf8.RuneCountInString(name) <= 80 && !strings.ContainsFunc(name, unicode.IsControl)
}

func validateTokens(tokens, aliases map[string]string) error {
	if tokens == nil {
		return errors.New("expected tokens object")
	}

	for key, value := range tokens {
		if alias, ok := aliases[key]; ok && value == alias {
			continue
		}

		if key == "sidebar-background" || key == "button-background" {
			if validBackground(value) {
				continue
			}
		} else if pattern := requiredTokens[key]; pattern != nil && pattern.MatchString(value) {
			continue
		}

		return fmt.Errorf("invalid theme token %q", key)
	}

	return nil
}

// Register accepts the same validated definition from any source. Duplicate keys are rejected.
func (c *Catalog) Register(file string, m Manifest) error {
	if !fs.ValidPath(file) || filepath.Base(file) != file || strings.ContainsAny(file, `\:`) || len(file) > 128 || !strings.HasSuffix(file, ".json") || len(file) <= 5 || strings.ContainsFunc(file, unicode.IsControl) {
		return errors.New("invalid theme filename")
	}

	if len(c.entries) >= maxEntries {
		return errors.New("theme catalog is full")
	}

	for _, e := range c.entries {
		if e.File == file {
			return errors.New("duplicate theme filename")
		}
	}

	m.Name = strings.TrimSpace(m.Name)
	if !validHeader(m.Version, m.Name) || !validBase(m.Base) {
		return errors.New("expected version 1, a display name, and a built-in base")
	}

	if err := validateTokens(m.Tokens, nil); err != nil {
		return err
	}

	m.Tokens = maps.Clone(m.Tokens)
	if m.Appearance != nil {
		if err := compileAppearance(m.Appearance, m.Tokens); err != nil {
			return err
		}
		// Publish only the validated, normalized representation.
		m.Appearance = nil
	}

	c.entries = append(c.entries, Entry{file, m})

	return nil
}

// Entries returns definitions in registration order. The folder loader registers in filename order.
func (c Catalog) Entries() []Entry {
	entries := append([]Entry{}, c.entries...)
	for i := range entries {
		entries[i].Tokens = maps.Clone(entries[i].Tokens)
	}

	return entries
}
