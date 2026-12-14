package model

import (
	"slices"
	"strings"

	"campfire/internal/shared/gamepath"
	"campfire/internal/shared/validation"
)

// BackupMode selects the contents of one backup, independently of server settings.
type BackupMode string

// Backup modes distinguish complete installations from declared save data.
const (
	BackupModeFull     BackupMode = "full"
	BackupModeSavedata BackupMode = "savedata"
)

// Normalized treats backups created before modes existed as full snapshots.
func (m BackupMode) Normalized() BackupMode {
	if m == "" {
		return BackupModeFull
	}

	return m
}

// ArchiveName makes new snapshots recognizable without opening their metadata.
func (m BackupMode) ArchiveName(id string) string {
	return string(m.Normalized()) + "-" + id + ".tar.gz"
}

// SavedataPath selects a literal file or recursive directory below the game-data root.
type SavedataPath struct {
	Path     string `json:"path"`
	Required bool   `json:"required"`
}

// BackupOptions carries capture paths and optional portable archive metadata.
type BackupOptions struct {
	Definition    *BackupDefinition `json:"definition,omitempty"`
	StopServer    bool              `json:"stop_server,omitempty"`
	Mode          BackupMode        `json:"mode"`
	Paths         []SavedataPath    `json:"paths,omitempty"`
	EmberRevision string            `json:"ember_revision,omitempty"`
}

// BackupMetadataName is reserved inside backup archives for their restore contract.
const BackupMetadataName = ".campfire-backup.json"

// UpgradeStoredSavedataPaths drops obsolete optional declarations only from a
// freshly decoded Ember. Never apply this to new definitions or capture roots.
func (e *Ember) UpgradeStoredSavedataPaths() {
	obsolete := func(p SavedataPath) bool { return !p.Required && gamepath.Reserved(p.Path) }
	if !slices.ContainsFunc(e.SavedataPaths, obsolete) {
		return
	}

	// Leave malformed lists intact for ordinary validation and explicit repair.
	// Removing entries must not hide invalid paths, overlaps or size violations.
	if validateSavedataPaths(e.SavedataPaths, gamepath.ValidRelative) == nil {
		e.SavedataPaths = slices.DeleteFunc(e.SavedataPaths, obsolete)
	}
}

// UpgradeMissingSavedataPaths reads historical save selections. A private path
// may be removed only when the original manifest recorded that it was absent.
// Leave invalid selections intact for normal manifest validation.
func (o *BackupOptions) UpgradeMissingSavedataPaths(missing []string) []string {
	if o.Mode != BackupModeSavedata || !slices.ContainsFunc(missing, gamepath.Reserved) {
		return missing
	}

	if len(missing) > len(o.Paths) || validateSavedataPaths(o.Paths, gamepath.ValidRelative) != nil {
		return missing
	}

	omit := make(map[string]bool)

	for _, name := range missing {
		if !gamepath.Reserved(name) {
			continue
		}

		if omit[name] || !slices.Contains(o.Paths, SavedataPath{Path: name}) {
			return missing
		}

		omit[name] = true
	}

	o.Paths = slices.DeleteFunc(o.Paths, func(p SavedataPath) bool { return omit[p.Path] })

	return slices.DeleteFunc(missing, gamepath.Reserved)
}

// ValidateSavedataPaths rejects ambiguous roots and paths that could escape game data.
func ValidateSavedataPaths(paths []SavedataPath) error {
	return validateSavedataPaths(paths, gamepath.Valid)
}

func validateSavedataPaths(paths []SavedataPath, valid func(string, bool) bool) error {
	if len(paths) > 64 {
		return validation.New("backup.mode.path_limit")
	}

	for i, item := range paths {
		p := item.Path
		if !valid(p, false) || strings.ContainsAny(p, "*?[]{}$") || p == BackupMetadataName || strings.HasPrefix(p, BackupMetadataName+"/") {
			return validation.New("backup.mode.unsafe_path")
		}

		for _, other := range paths[:i] {
			if p == other.Path || strings.HasPrefix(p, other.Path+"/") || strings.HasPrefix(other.Path, p+"/") {
				return validation.New("backup.mode.overlapping_paths")
			}
		}
	}

	return nil
}

// Includes reports whether a name belongs to a selected root.
func (o BackupOptions) Includes(name string) bool {
	if o.Mode.Normalized() == BackupModeFull {
		return true
	}

	for _, item := range o.Paths {
		if name == item.Path || strings.HasPrefix(name, item.Path+"/") {
			return true
		}
	}

	return false
}

// Validate checks a backup request independently at the panel and Spark boundaries.
func (o BackupOptions) Validate() error {
	switch o.Mode.Normalized() {
	case BackupModeFull:
		if len(o.Paths) != 0 {
			return validation.New("backup.mode.full_with_paths")
		}
	case BackupModeSavedata:
		if len(o.Paths) == 0 {
			return validation.New("backup.mode.missing_paths")
		}
	default:
		return validation.New("backup.mode.invalid")
	}

	return ValidateSavedataPaths(o.Paths)
}
