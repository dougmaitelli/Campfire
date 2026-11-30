package fileops

import "campfire/internal/spark/runtime/fileops/gamepath"

// Staging prefixes used for private file publication.
const (
	ArchiveStagingPrefix = gamepath.ArchiveStagingPrefix
	UploadStagingPrefix  = gamepath.UploadStagingPrefix
)

// IsStagingName identifies private staging directory entries.
func IsStagingName(name string) bool { return gamepath.IsStagingName(name) }

// ReservedPath identifies paths in a private staging area.
func ReservedPath(value string) bool { return gamepath.Reserved(value) }
