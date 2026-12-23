package service

import (
	"context"
	"embed"
	"strings"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/buildinfo"
)

// Tagged packages include the same git-cliff output published on GitHub.
//
//go:embed all:releases
var panelNotes embed.FS

// PanelChangelog describes only the installed release, not a newer available one.
type PanelChangelog struct {
	Version      string             `json:"version"`
	RefreshAfter int                `json:"refresh_after"`
	Sections     []ChangelogSection `json:"sections,omitempty"`
}

// ChangelogSection contains plain text, never publisher-supplied HTML or URLs.
type ChangelogSection struct {
	Title   string   `json:"title"`
	Changes []string `json:"changes"`
}

// Changelog only accepts the installed release, even if a tab that was open
// during an upgrade tries to renew or acknowledge its previous reservation.
func (s *AuthService) Changelog(ctx context.Context, actor Principal, version, tab string, acknowledge bool) (*PanelChangelog, error) {
	if !actor.ownSession() || !actor.Admin {
		return nil, repository.ErrAccessDenied
	}

	if version != buildinfo.Version || !panelReleaseTag(version) {
		return nil, nil
	}

	if acknowledge {
		return nil, s.store.AcknowledgeChangelog(ctx, actor.UserID, version, tab)
	}

	reserved, err := s.store.ReserveChangelog(ctx, actor.UserID, version, tab, s.now())
	if err != nil || !reserved {
		return nil, err
	}

	return installedChangelog(version), nil
}

func installedChangelog(version string) *PanelChangelog {
	// Custom builds without bundled notes still link to the exact release.
	notes, _ := panelNotes.ReadFile("releases/" + version + "/CHANGELOG.md")

	return &PanelChangelog{
		Version:      version,
		RefreshAfter: int(repository.ChangelogLease.Seconds() / 2),
		Sections:     changelogSections(string(notes)),
	}
}

// cliff.toml emits ordered headings and one subject with a commit link per line.
func changelogSections(notes string) []ChangelogSection {
	var sections []ChangelogSection

	for line := range strings.Lines(notes) {
		line = strings.TrimSpace(line)
		if title, ok := strings.CutPrefix(line, "### "); ok {
			if _, label, ordered := strings.Cut(title, "-->"); ordered {
				title = strings.TrimSpace(label)
			}

			sections = append(sections, ChangelogSection{Title: title})

			continue
		}

		change, ok := strings.CutPrefix(line, "- ")
		if !ok || len(sections) == 0 {
			continue
		}

		if i := strings.LastIndex(change, " (["); i >= 0 && strings.Contains(change[i:], "](https://github.com/dougmaitelli/Campfire/commit/") {
			change = change[:i]
		}

		section := &sections[len(sections)-1]
		section.Changes = append(section.Changes, change)
	}

	return sections
}
