package service

import (
	"encoding/json"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

func TestLegacyEmberURLImport(t *testing.T) {
	const native = `schema: 2
name: Game
images: {artUrl: "alpine:3.22"}
startup: sleep 60
work_dir: /data
user: "1000"
artUrl: /logo.svg
updateUrl: https://example.org/game.json
`

	preview := PreviewEmber([]byte(native), ImportOptions{})
	if preview.Ember == nil || preview.Definition != native || preview.Ember.ArtURL != "/logo.svg" || preview.Ember.UpdateURL != "https://example.org/game.json" || preview.Ember.Images["artUrl"] != "alpine:3.22" {
		t.Fatal("legacy YAML preview lost source or metadata", preview)
	}

	store := &importMemoryStore{}

	saved, err := NewEmberService(store).ImportDefinition(t.Context(), []byte(native), ImportOptions{})
	if err != nil || saved.ArtURL != preview.Ember.ArtURL || saved.UpdateURL != preview.Ember.UpdateURL {
		t.Fatal("import lost legacy URLs", saved, err)
	}

	for _, extra := range []string{
		`art_url: ""`, "update_url: null", "artUrl: /another.svg", "ART_URL: /other.svg",
		"unsupported: true", "origin: {updateUrl: nested}",
		"readiness: {strip_ansi: true, any: [{value: Ready}]}",
		"configs: [{path: config.json, parser: json, strings: true, values: {port: '1234'}}]",
	} {
		report := PreviewEmber([]byte(native+extra), ImportOptions{SourceURL: "https://example.org/override"})
		if report.Ember != nil || len(report.Errors) == 0 {
			t.Fatal("accepted invalid YAML with source override", extra)
		}
	}
}

func TestEmberArtworkValidationAndNativeImport(t *testing.T) {
	for _, value := range []string{"", "https://cdn.example.test/games/art.webp", "/game-art/game.svg"} {
		if err := model.ValidateArtURL(value); err != nil {
			t.Fatal("valid artwork rejected", value, err)
		}
	}

	for _, value := range []string{"http://example.test/art.png", "javascript:alert(1)", "//example.test/art.png", "https://user:password@example.test/art.png", "/\\example.test/art.png", "https://example.test/a\n.png", strings.Repeat("/", 2049)} {
		if err := model.ValidateArtURL(value); err == nil {
			t.Fatal("invalid artwork accepted", value)
		}
	}

	var definition map[string]any
	if err := json.Unmarshal(eggFixture(t, "native.json"), &definition); err != nil {
		t.Fatal(err)
	}

	definition["art_url"] = "https://cdn.example.test/game.png"

	data, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}

	preview := PreviewEmber(data, ImportOptions{})
	if len(preview.Errors) != 0 || preview.Ember == nil || preview.Ember.ArtURL != "https://cdn.example.test/game.png" {
		t.Fatal("native import lost or failed to normalize artwork", preview)
	}

	var exported model.Ember
	if err := json.Unmarshal([]byte(preview.Definition), &exported); err != nil || exported.ArtURL != preview.Ember.ArtURL {
		t.Fatal("exported definition lost artwork", exported.ArtURL, err)
	}

	exported.ArtURL = " https://cdn.example.test/game.png "
	if err := validateEmber(&exported); err != nil || exported.ArtURL != preview.Ember.ArtURL {
		t.Fatal("saved artwork URL was not normalized", exported.ArtURL, err)
	}
}
