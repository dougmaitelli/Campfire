package model

// FileExecution is Spark's admission contract, not a wire value. A staged
// build is an exclusive worker that must publish a complete new destination.
type FileExecution uint8

// Execution policies distinguish command-reader work, bounded workers and session control.
const (
	FileUnclassified FileExecution = iota
	FileInline
	FileReadScan
	FileMeasurement
	FileExclusiveWorker
	FileStagedBuild
	FileSession // the existing session owns its worker, progress and cancellation
)

// Execution has no implicit inline fallback. New operations must choose how
// they use the command reader, server lock and (for new results) publication.
func (q FileRequest) Execution() FileExecution {
	switch q.Operation {
	case FileOperationSearch, FileOperationChecksum, FileOperationArchiveBrowse:
		return FileReadScan
	case FileOperationDiskUsage:
		return FileMeasurement
	case FileOperationCopy, FileOperationCompress:
		return FileStagedBuild
	case FileOperationBackupList, FileOperationDelete, FileOperationExtract, FileOperationMkdir, FileOperationWrite, FileOperationUploadBegin, FileOperationUploadChunk, FileOperationUploadCommit, FileOperationBackupUploadBegin, FileOperationBackupUploadCommit, FileOperationCompressStart, FileOperationExtractStart:
		return FileExclusiveWorker
	case FileOperationChmod:
		if q.Recursive {
			return FileExclusiveWorker
		}

		return FileInline
	case FileOperationCompressStatus, FileOperationCompressCancel, FileOperationExtractStatus, FileOperationExtractResolve, FileOperationExtractCancel:
		return FileSession
	case FileOperationList:
		// Legacy non-browser lists also recover abandoned staging directories.
		if q.Browse == nil {
			return FileExclusiveWorker
		}

		return FileInline
	case FileOperationRead, FileOperationRename, FileOperationStat, FileOperationReadChunk, FileOperationUploadCancel, FileOperationBackupRead, FileOperationBackupDelete, FileOperationBackupUploadChunk, FileOperationBackupUploadCancel:
		return FileInline
	default:
		return FileUnclassified
	}
}
