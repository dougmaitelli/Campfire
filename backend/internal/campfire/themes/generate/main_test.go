package main

import (
	"path/filepath"
	"testing"

	"campfire/internal/campfire/themes"
)

func TestShippedThemes(t *testing.T) {
	examples := filepath.Join("../../../../..", "config/themes")

	files, err := filepath.Glob(filepath.Join(examples, "*.json"))
	if err != nil {
		t.Fatal(err)
	}

	if len(files) == 0 || len(themes.LoadDirectory(examples).Entries()) != len(files) {
		t.Fatal("not all shipped examples passed the installed manifest loader")
	}
}
