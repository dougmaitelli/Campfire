package service

import (
	"bytes"
	"os"
	"testing"

	"campfire/internal/shared/buildinfo"
)

func TestBundledPanelChangelog(t *testing.T) {
	binary := os.Getenv("CAMPFIRE_TEST_BINARY")
	if binary == "" {
		t.Skip("only tagged packages require bundled release notes")
	}

	version := buildinfo.Version
	if !panelReleaseTag(version) {
		t.Fatalf("unexpected release tag %q", version)
	}

	notes, err := os.ReadFile("releases/" + version + "/CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}

	panel, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Contains(panel, notes) {
		t.Fatalf("panel binary does not contain the generated changelog for %s", version)
	}

	for _, section := range installedChangelog(version).Sections {
		if section.Title != "" && len(section.Changes) > 0 {
			return
		}
	}

	t.Fatalf("no displayable changes in the embedded changelog for %s", version)
}
