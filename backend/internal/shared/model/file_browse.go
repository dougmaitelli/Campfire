package model

import (
	"io/fs"
	"strings"
	"unicode"
)

// MaxFolderDepth counts folders below the server data root (depth zero).
const MaxFolderDepth = 64

// FileListingLimit bounds metadata sent in one directory listing.
const FileListingLimit = 1000

// FileBrowseOptions opts into bounded partial browser listings. Other clients
// (e.g. SFTP) require either a complete listing or an explicit error.
type FileBrowseOptions struct {
	Reveal string `json:"reveal,omitempty"`
}

// FolderDepth takes a validated Spark-relative directory path.
func FolderDepth(folder string) int {
	if folder == "." {
		return 0
	}

	return 1 + strings.Count(folder, "/")
}

// ValidateBrowse applies the same absolute depth policy to search and navigation.
func (q FileRequest) ValidateBrowse() error {
	if q.ExpectedKind != "" && (q.Operation != FileOperationDelete || q.ExpectedKind != FileKindFile && q.ExpectedKind != FileKindDirectory) {
		return &FileError{Code: FileInvalid, Message: "Expected kind requires a file or directory delete request."}
	}

	if q.Browse != nil {
		n := q.Browse.Reveal
		if q.Operation != FileOperationList || n != "" && (n == "." || len(n) > 255 || !fs.ValidPath(n) || strings.ContainsAny(n, `/\`) || strings.ContainsFunc(n, unicode.IsControl)) {
			return &FileError{Code: FileInvalid, Message: "Reveal requires a single filename in the listed directory."}
		}
	}

	if (q.Browse != nil || q.Operation == FileOperationSearch || q.Operation == FileOperationDiskUsage) && FolderDepth(q.Path) > MaxFolderDepth {
		return &FileError{Code: FileLimitExceeded, Message: "Folder is beyond the browser depth limit."}
	}

	return nil
}

// BoundBrowserListing preserves the requested row even if its directory is wider
// than the ordinary listing window. A bounded view never implies a complete list.
func (r *FileResult) BoundBrowserListing(q FileRequest) {
	if q.Browse == nil {
		return
	}

	atDepth := FolderDepth(q.Path) >= MaxFolderDepth

	var target *FileEntry

	rows := r.Entries[:0]
	for _, entry := range r.Entries {
		if atDepth && entry.Kind == FileKindDirectory {
			r.Incomplete = true
			continue
		}

		if len(rows) < FileListingLimit {
			rows = append(rows, entry)
		} else {
			r.Incomplete = true

			if entry.Name == q.Browse.Reveal {
				target = &entry
			}
		}
	}

	if target != nil {
		rows[len(rows)-1] = *target
	}

	r.Entries = rows
}
