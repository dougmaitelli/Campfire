package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

func TestValidateConfigurationLeavesFilesAndMissingParentsUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.properties")

	const original = "port=1\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	d := runtimeFixture()

	d.Ember.Configs = []model.ConfigFile{
		{Path: "server.properties", Parser: "properties", Values: map[string]string{"port": "2"}},
		{Path: "nested/new/server.json", Parser: "json", Create: true, Values: map[string]string{"users.0.name": "first"}},
		{Path: "nested/new/server.json", Parser: "json", Values: map[string]string{"users.*.name": "second"}},
	}
	if err := validateConfiguration(dir, d); err != nil {
		t.Fatal(err)
	}

	d.Ember.Configs = append(d.Ember.Configs, model.ConfigFile{Path: "missing.yaml", Parser: "yaml"})
	if err := validateConfiguration(dir, d); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing required file error, got %v", err)
	}

	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("preflight created files or directories: %v, %v", entries, err)
	}

	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("preflight replaced existing file: %v", err)
	}

	if data, err := os.ReadFile(path); err != nil || string(data) != original {
		t.Fatalf("preflight changed existing file: %q, %v", data, err)
	}
}

func TestValidateConfigurationRejectsInvalidInputs(t *testing.T) {
	for _, tt := range []struct {
		name              string
		parser            model.ConfigParser
		input, key, value string
	}{
		{"malformed JSON", "json", `{"port":`, "port", "2"},
		{"malformed YAML", "yaml", "port: [", "port", "2"},
		{"scalar traversal", "json", `{"port":1}`, "port.number", "2"},
		{"unknown string variable", "yaml", "port: 1", "port", "{{string:MISSING}}"},
		{"expanded properties newline", "properties", "port=1", "port", "{{VALUE}}"},
		{"expanded INI newline", "ini", "port=1", "port", "{{VALUE}}"},
		{"expanded file newline", "file", "port 1", "port ", "{{VALUE}}"},
		{"oversized input", "file", strings.Repeat("a", (1<<20)+1), "port ", "port 2"},
		{"oversized output", "properties", strings.Repeat("a", 1<<20), "port", "2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()

			path := filepath.Join(dir, "server")
			if err := os.WriteFile(path, []byte(tt.input), 0600); err != nil {
				t.Fatal(err)
			}

			d := runtimeFixture()
			d.Configuration.Variables = map[string]string{"VALUE": "2\nother=3"}

			d.Ember.Configs = []model.ConfigFile{{Path: "server", Parser: tt.parser, Create: true, Values: map[string]string{tt.key: tt.value}}}
			if err := validateConfiguration(dir, d); err == nil {
				t.Fatal("preflight accepted invalid configuration")
			}

			if data, err := os.ReadFile(path); err != nil || string(data) != tt.input {
				t.Fatalf("preflight changed invalid file: %v", err)
			}
		})
	}
}

func TestValidateConfigurationRejectsUnsafeCreation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink("file", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "parent")); err != nil {
		t.Fatal(err)
	}

	d := runtimeFixture()
	for _, name := range []string{"../outside", "/absolute", "file/child", "link", "parent/child", "new"} {
		d.Ember.Configs = []model.ConfigFile{
			{Path: "new/nested.json", Parser: "json", Create: true},
			{Path: name, Parser: "json", Create: true},
		}
		if err := validateConfiguration(dir, d); err == nil {
			t.Errorf("preflight accepted unsafe path %q", name)
		}
	}

	if _, err := os.Lstat(filepath.Join(dir, "new")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preflight created parent: %v", err)
	}
}

func TestConfigureRevalidatesAfterPreflight(t *testing.T) {
	dir := t.TempDir()
	d := runtimeFixture()

	d.Ember.Configs = []model.ConfigFile{{Path: "server.json", Parser: "json", Create: true, Values: map[string]string{"port": "2"}}}
	if err := validateConfiguration(dir, d); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "server.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := configure(dir, d); err == nil {
		t.Fatal("apply accepted a malformed file created after preflight")
	}

	if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
		t.Fatalf("apply overwrote changed file: %q, %v", data, err)
	}
}
