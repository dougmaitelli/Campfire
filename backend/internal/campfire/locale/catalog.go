package locale

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"campfire/internal/shared/locales"

	"golang.org/x/text/language"
)

// English is the source language of authored diagnostics and stored notifications.
const English = "en"

type catalog struct {
	Validation map[string]string `json:"validation"`
	Messages   map[string]string `json:"messages"`
	Conditions map[string]string `json:"conditions"`
}

// Registry holds immutable, language-tagged catalogs.
type Registry struct{ catalogs map[string]catalog }

// Load reads <language-tag>.json catalogs from a directory in fsys.
func Load(fsys fs.FS, dir string) (*Registry, error) {
	names, err := fs.Glob(fsys, path.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}

	r := &Registry{catalogs: map[string]catalog{}}

	for _, name := range names {
		key := strings.TrimSuffix(path.Base(name), ".json")

		tag, err := language.Parse(key)
		if err != nil || tag.String() != key {
			return nil, fmt.Errorf("invalid catalog name %q", name)
		}

		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}

		var c catalog
		if err := json.Unmarshal(data, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}

		r.catalogs[key] = c
	}

	if _, ok := r.catalogs[English]; !ok {
		return nil, fmt.Errorf("missing %s catalog", English)
	}

	return r, nil
}

var bundled = func() *Registry {
	r, err := Load(locales.Files, ".")
	if err != nil {
		panic(err)
	}

	return r
}()

// Translator renders authored messages for one negotiated language.
type Translator struct {
	tag     string
	catalog catalog
}

// Language returns the selected catalog's language tag.
func (t Translator) Language() string { return t.tag }

// Text renders a stable message key. An unknown key has no translation.
func (t Translator) Text(key string, args ...any) string {
	text := t.catalog.Messages[key]
	if text == "" || len(args) == 0 {
		return text
	}

	return fmt.Sprintf(text, args...)
}

// For returns the bundled translator for a language or its supported parent.
func For(tag string) Translator { return bundled.Negotiate("", tag) }
