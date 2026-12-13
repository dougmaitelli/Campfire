// Package gamepath defines portable, lexical rules for server-data paths.
package gamepath

import (
	"io/fs"
	"path"
	"strings"
	"unicode"
)

// Private staging prefixes are not part of the public game-data namespace.
const (
	BuildStagingPrefix   = ".campfire-build-"
	ArchiveStagingPrefix = ".campfire-archive-"
	UploadStagingPrefix  = ".campfire-upload-"
)

// IsStagingName reports whether a component belongs to a private staging area.
func IsStagingName(name string) bool {
	return strings.HasPrefix(name, BuildStagingPrefix) || strings.HasPrefix(name, ArchiveStagingPrefix) || strings.HasPrefix(name, UploadStagingPrefix)
}

// Reserved reports whether any path component uses a private staging name.
func Reserved(value string) bool {
	for part := range strings.SplitSeq(path.Clean(value), "/") {
		if IsStagingName(part) {
			return true
		}
	}

	return false
}

// Valid checks a public game-data path without touching the filesystem.
func Valid(value string, rootAllowed bool) bool {
	return ValidRelative(value, rootAllowed) && !Reserved(value)
}

// ValidRelative checks path syntax only, including private staging names.
// Use Valid for paths that can select or publish game data.
func ValidRelative(value string, rootAllowed bool) bool {
	if value == "." {
		return rootAllowed
	}

	return len(value) > 0 && len(value) <= 1024 && fs.ValidPath(value) && !strings.ContainsAny(value, "\\\x00") && !strings.ContainsFunc(value, unicode.IsControl)
}
