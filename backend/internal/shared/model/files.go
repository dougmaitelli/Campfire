package model

import (
	"strings"
	"time"
	"unicode"
)

// FileOperation identifies a file-management or backup-file operation.
type FileOperation string

// File operations keep their JSON values across panel and Spark transports.
const (
	FileOperationList               FileOperation = "list"
	FileOperationSearch             FileOperation = "search"
	FileOperationDiskUsage          FileOperation = "disk.usage"
	FileOperationChecksum           FileOperation = "checksum"
	FileOperationArchiveBrowse      FileOperation = "archive.browse"
	FileOperationRead               FileOperation = "read"
	FileOperationWrite              FileOperation = "write"
	FileOperationMkdir              FileOperation = "mkdir"
	FileOperationCopy               FileOperation = "copy"
	FileOperationRename             FileOperation = "rename"
	FileOperationDelete             FileOperation = "delete"
	FileOperationChmod              FileOperation = "chmod"
	FileOperationStat               FileOperation = "stat"
	FileOperationReadChunk          FileOperation = "read.chunk"
	FileOperationUploadBegin        FileOperation = "upload.begin"
	FileOperationUploadChunk        FileOperation = "upload.chunk"
	FileOperationUploadCommit       FileOperation = "upload.commit"
	FileOperationUploadCancel       FileOperation = "upload.cancel"
	FileOperationCompress           FileOperation = "compress"
	FileOperationExtract            FileOperation = "extract"
	FileOperationExtractStart       FileOperation = "extract.start"
	FileOperationExtractStatus      FileOperation = "extract.status"
	FileOperationExtractResolve     FileOperation = "extract.resolve"
	FileOperationExtractCancel      FileOperation = "extract.cancel"
	FileOperationBackupList         FileOperation = "backup.list"
	FileOperationBackupRead         FileOperation = "backup.read"
	FileOperationBackupDelete       FileOperation = "backup.delete"
	FileOperationBackupUploadBegin  FileOperation = "backup.upload.begin"
	FileOperationBackupUploadChunk  FileOperation = "backup.upload.chunk"
	FileOperationBackupUploadCommit FileOperation = "backup.upload.commit"
	FileOperationBackupUploadCancel FileOperation = "backup.upload.cancel"
)

// IsReadScan identifies bounded read-only walks dispatched outside the command reader.
func (o FileOperation) IsReadScan() bool {
	plan := (FileRequest{Operation: o}).Execution()
	return plan == FileReadScan || plan == FileMeasurement
}

// IsBackupUpload identifies archive ingestion, isolated from game-file uploads.
func (o FileOperation) IsBackupUpload() bool { return strings.HasPrefix(string(o), "backup.upload.") }

// IsBackup identifies operations routed to immutable backup storage.
func (o FileOperation) IsBackup() bool { return strings.HasPrefix(string(o), "backup.") }

// IsUpload identifies operations belonging to a chunked upload session.
func (o FileOperation) IsUpload() bool { return strings.HasPrefix(string(o), "upload.") }

// FileLimit bounds each transfer to fit the authenticated command protocol.
const FileLimit = 1 << 20

// FileTransferLimit bounds streamed files without increasing command message sizes.
const FileTransferLimit int64 = 100 << 30

// DefaultUploadLimit is the default per-file upload ceiling, independently of downloads.
const DefaultUploadLimit int64 = 1 << 30

// FileSearchResultLimit bounds a single filename-search response.
const FileSearchResultLimit = 100

// ValidSearchQuery accepts single-line literal queries. Slashes are only meaningful in content mode.
func (q FileRequest) ValidSearchQuery() bool {
	query := q.Query
	return strings.TrimSpace(query) != "" && len(query) <= 255 && (q.SearchContents || !strings.ContainsAny(query, `/\`)) && !strings.ContainsFunc(query, unicode.IsControl)
}

// FileRequest describes contained game file access or immutable backup list/read access.
// Spark protocol paths are relative; HTTP translates server-data-rooted paths.
type FileRequest struct {
	ExpectedKind   FileKind            `json:"expected_kind,omitempty"`
	Browse         *FileBrowseOptions  `json:"browse,omitempty"`
	Recursive      bool                `json:"recursive,omitempty"`
	SearchContents bool                `json:"search_contents,omitempty"`
	Query          string              `json:"query,omitempty"`
	Mode           uint32              `json:"mode,omitempty"`
	ServerID       string              `json:"server_id"`
	Operation      FileOperation       `json:"operation"`
	Path           string              `json:"path"`
	Paths          []string            `json:"paths,omitempty"`
	Destination    string              `json:"destination,omitempty"`
	Data           []byte              `json:"data,omitempty"`
	Revision       string              `json:"revision,omitempty"`
	Offset         int64               `json:"offset,omitempty"`
	Size           int64               `json:"size,omitempty"`
	UploadID       string              `json:"upload_id,omitempty"`
	UploadLimit    int64               `json:"upload_limit,omitempty"`
	Compression    *CompressionRequest `json:"compression,omitempty"`
	Extraction     *ExtractionRequest  `json:"extraction,omitempty"`
	// Set by the authenticated panel, never trusted from browser input.
	CompressionOwner string `json:"compression_owner,omitempty"`
	ExtractionOwner  string `json:"extraction_owner,omitempty"`
}

// ReadChunkLimit bounds one read by the request and the bytes left in the file.
// The caller has checked that Offset is in [0, fileSize].
func (q *FileRequest) ReadChunkLimit(fileSize int64) int64 {
	count := int64(FileLimit)
	if q.Size > 0 {
		count = min(count, q.Size)
	}

	return min(count, fileSize-q.Offset)
}

// FileEntry describes a directory child without following symbolic links.
type FileEntry struct {
	FolderBytes *int64            `json:"folder_bytes,omitempty"`
	SizePartial bool              `json:"size_partial,omitempty"`
	Match       *FileContentMatch `json:"match,omitempty"`
	Portable    bool              `json:"portable,omitempty"`
	BackupMode  BackupMode        `json:"backup_mode,omitempty"`
	Mode        uint32            `json:"mode"`
	Name        string            `json:"name"`
	Kind        FileKind          `json:"kind"`
	Size        int64             `json:"size"`
	ModifiedAt  time.Time         `json:"modified_at"`
}

// FileResult contains a listing, bounded bytes, or a successful mutation acknowledgement.
type FileResult struct {
	RefreshAfterMS int64              `json:"refresh_after_ms,omitempty"`
	SHA256         string             `json:"sha256,omitempty"`
	Incomplete     bool               `json:"incomplete,omitempty"`
	ServerID       string             `json:"server_id"`
	Path           string             `json:"path"`
	Entries        []FileEntry        `json:"entries,omitempty"`
	Data           []byte             `json:"data,omitempty"`
	Revision       string             `json:"revision,omitempty"`
	Size           int64              `json:"size,omitempty"`
	UploadID       string             `json:"upload_id,omitempty"`
	Compression    *CompressionStatus `json:"compression,omitempty"`
	Extraction     *ExtractionStatus  `json:"extraction,omitempty"`
}

// ValidDownloadStat reports whether a stat describes one regular file within the transfer limit.
func (r *FileResult) ValidDownloadStat() bool {
	return len(r.Entries) == 1 && r.Entries[0].Kind == FileKindFile && r.Size >= 0 && r.Size <= FileTransferLimit
}

// ValidBackupChunk requires bounded progress. Archive readers stop at the
// declared size, without requesting a final empty chunk or a file revision.
func (r *FileResult) ValidBackupChunk(size, offset int64) bool {
	return r.Size == size && offset >= 0 && offset < size &&
		len(r.Data) > 0 && len(r.Data) <= FileLimit && int64(len(r.Data)) <= size-offset
}

// ValidReadChunk checks a reply against the original stat and the requested range.
// Short reads may make progress; an empty reply is valid only at EOF.
func (r *FileResult) ValidReadChunk(q *FileRequest, fileSize int64) bool {
	if q.Revision == "" || r.Revision != q.Revision || r.Size != fileSize || q.Offset < 0 || q.Offset > fileSize {
		return false
	}

	if len(r.Data) == 0 {
		return q.Offset == fileSize
	}

	return int64(len(r.Data)) <= q.ReadChunkLimit(fileSize)
}

// FileError is a transport-independent, safe error exposed to operators.
type FileError struct {
	reason  error
	Code    FileErrorCode
	Message string
}

// FileProblem preserves an authored diagnostic under its protocol category. Errors
// received from a Spark carry only its original message, not a local template.
func FileProblem(code FileErrorCode, reason error) *FileError {
	return &FileError{Code: code, Message: reason.Error(), reason: reason}
}
func (e *FileError) Unwrap() error { return e.reason }
func (e *FileError) Error() string { return e.Message }
