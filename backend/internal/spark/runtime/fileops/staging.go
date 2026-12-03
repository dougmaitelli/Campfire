package fileops

import (
	"strings"

	"campfire/internal/spark/runtime/fileops/gamepath"
)

// Staging prefixes used for private file publication.
const (
	ArchiveStagingPrefix = gamepath.ArchiveStagingPrefix
	UploadStagingPrefix  = gamepath.UploadStagingPrefix
)

// generatedStage identifies names created with crypto/rand.Text. A reserved
// prefix alone is not evidence that cleanup owns an entry.
func generatedStage(name, prefix string) bool {
	id, ok := strings.CutPrefix(name, prefix)
	return ok && len(id) >= 20 && strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

// IsStagingName identifies private staging directory entries.
func IsStagingName(name string) bool { return gamepath.IsStagingName(name) }

// ReservedPath identifies paths in a private staging area.
func ReservedPath(value string) bool { return gamepath.Reserved(value) }
