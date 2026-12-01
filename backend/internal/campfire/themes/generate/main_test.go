package main

import (
	"os"
	"path/filepath"
	"testing"

	"campfire/internal/campfire/themes"
)

func TestShippedThemes(t *testing.T) {
	root := "../../../../.."
	dir := filepath.Join(root, "web/src/themes")

	want, err := stylesheet(filepath.Join(dir, "builtins"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "builtins.css"))
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != want {
		t.Fatal("built-in CSS is stale: run go generate ./internal/campfire/themes from backend/")
	}

	examples := filepath.Join(root, "config/themes")

	files, err := filepath.Glob(filepath.Join(examples, "*.json"))
	if err != nil {
		t.Fatal(err)
	}

	if len(files) == 0 || len(themes.LoadDirectory(examples).Entries()) != len(files) {
		t.Fatal("not all shipped examples passed the installed manifest loader")
	}
}
