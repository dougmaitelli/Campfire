//go:build !production

package devmock

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"path"
	"sort"
	"strings"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/archivemanifest"

	"gorm.io/gorm"
)

func fileError(code model.FileErrorCode, message string) error {
	return &model.FileError{Code: code, Message: message}
}

func revision(data string) string {
	hash := sha256.Sum256([]byte(data))
	return hex.EncodeToString(hash[:])
}

func mockFileContent(data string) string {
	if encoded, ok := strings.CutPrefix(data, "\x00archive:"); ok {
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil {
			return string(decoded)
		}
	}

	return data
}

func cleanPath(value string) (string, error) {
	value = path.Clean(value)
	if path.IsAbs(value) || value == ".." || strings.HasPrefix(value, "../") || strings.ContainsAny(value, "\x00\\") {
		return "", fileError(model.FileInvalid, "Use a relative game file path.")
	}

	return value, nil
}

// load returns a private DB snapshot. Release the shared runtime lock before
// base64 decoding or scanning any bytes from that snapshot.
func (r *Runtime) inspectFile(ctx context.Context, spark string, q model.FileRequest) (model.FileResult, error) {
	name, err := cleanPath(q.Path)
	if err != nil {
		return model.FileResult{}, err
	}

	result := model.FileResult{ServerID: q.ServerID, Path: name}

	r.mu.Lock()
	record, err := r.load(ctx, spark, q.ServerID)
	r.mu.Unlock()

	if err != nil {
		return result, err
	}

	if q.Operation == model.FileOperationDiskUsage {
		q.Path = name

		return devfixture.DiskUsage(ctx, q, record.Files, record.FileModes, time.Unix(1700000000, 0).UTC(), func(s string) int64 {
			if enc, ok := strings.CutPrefix(s, "\x00archive:"); ok {
				return int64(base64.StdEncoding.DecodedLen(len(enc)) - (len(enc) - len(strings.TrimRight(enc, "="))))
			}

			return int64(len(s))
		})
	}

	data, ok := record.Files[name]
	if !ok {
		return result, fileError(model.FileNotFound, "File not found.")
	}

	contents := mockFileContent(data)
	if q.Operation == model.FileOperationChecksum {
		result.SHA256 = revision(contents)
		return result, nil
	}

	result.Entries, err = archivemanifest.List(ctx, strings.NewReader(contents), int64(len(contents)), name)

	return result, err
}

// Files keeps small editable game files in SQLite, never on the host filesystem.
// Directory keys end in a slash; game-file keys do not.
func (r *Runtime) Files(ctx context.Context, spark string, request model.FileRequest) (model.FileResult, error) {
	if request.Operation == model.FileOperationUploadChunk || request.Operation == model.FileOperationUploadCommit {
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()

		select {
		case <-ctx.Done():
			return model.FileResult{}, ctx.Err()
		case <-timer.C:
		}
	}

	if request.Operation == model.FileOperationDiskUsage {
		return r.folderSizes.Measure(ctx, request, func() (model.FileResult, error) { return r.inspectFile(ctx, spark, request) })
	}

	result, err := r.files(ctx, spark, request)
	if err == nil && request.Operation == model.FileOperationCompress {
		r.folderSizes.Invalidate(request.ServerID, request.Destination)
	}

	r.folderSizes.After(request, &result, err)

	return result, err
}
func (r *Runtime) files(ctx context.Context, spark string, request model.FileRequest) (model.FileResult, error) {
	if request.Operation == model.FileOperationChecksum || request.Operation == model.FileOperationArchiveBrowse {
		return r.inspectFile(ctx, spark, request)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	record, err := r.load(ctx, spark, request.ServerID)
	if errors.Is(err, gorm.ErrRecordNotFound) && request.Operation == model.FileOperationBackupList {
		return model.FileResult{ServerID: request.ServerID, Path: request.Path}, nil
	}

	if err != nil {
		return model.FileResult{}, err
	}

	if request.Operation == model.FileOperationExtract || request.Operation.IsExtraction() {
		return model.FileResult{}, fileError(model.FileUnsupportedCapability, "Archive extraction and conflict resolution are not simulated. Use a real Spark for these operations.")
	}

	// As on Spark, only quota-preparing operations apply the delivered limit;
	// listing or deleting files must not silently apply a pending resize.
	switch request.Operation {
	case model.FileOperationWrite, model.FileOperationMkdir, model.FileOperationCopy, model.FileOperationUploadBegin, model.FileOperationUploadChunk, model.FileOperationUploadCommit, model.FileOperationCompress, model.FileOperationCompressStart:
		if spark != "mock-america" && (record.AppliedDiskMB == nil || *record.AppliedDiskMB != record.Deployment.Configuration.DiskMB) {
			if exceedsDiskLimit(record) {
				return model.FileResult{}, fileError(model.FileLimitExceeded, "Game data exceeds the saved disk allocation.")
			}
			record.AppliedDiskMB = new(record.Deployment.Configuration.DiskMB)
			if err := r.db.WithContext(ctx).Model(&record).Update("applied_disk_mb", *record.AppliedDiskMB).Error; err != nil {
				return model.FileResult{}, err
			}
		}
	}

	if request.Operation.IsCompression() {
		return r.compression(ctx, &record, request)
	}

	if request.Operation.IsBackup() {
		return r.backupFiles(ctx, record, request)
	}

	name, err := cleanPath(request.Path)
	if err != nil {
		return model.FileResult{}, err
	}

	result := model.FileResult{ServerID: request.ServerID, Path: name}
	if request.Operation.IsUpload() {
		return r.uploadFile(record, request, result)
	}

	if record.FileModes == nil {
		record.FileModes = make(map[string]uint32)
	}

	data, exists := record.Files[name]

	directory := name == "."
	if _, ok := record.Files[name+"/"]; ok {
		directory = true
	}

	switch request.Operation {
	case model.FileOperationList, model.FileOperationSearch:
		if !directory {
			return result, fileError(model.FileNotFound, "Directory not found.")
		}

		result.Entries = []model.FileEntry{}

		var budget model.ContentSearchBudget

		query := strings.ToLower(request.Query)

		for key, value := range record.Files {
			var match *model.FileContentMatch

			entryName := path.Base(key)
			if request.Operation == model.FileOperationSearch {
				prefix := ""
				if name != "." {
					prefix = name + "/"
				}

				if !strings.HasPrefix(key, prefix) || strings.HasSuffix(key, "/") {
					continue
				}

				if model.FolderDepth(path.Dir(key)) > model.MaxFolderDepth {
					result.Incomplete = true
					continue
				}

				if request.SearchContents {
					var partial bool

					match, partial = budget.Match(mockFileContent(value), query)
					result.Incomplete = result.Incomplete || partial

					if match == nil {
						continue
					}
				} else if !strings.Contains(strings.ToLower(entryName), query) {
					continue
				}

				entryName = strings.TrimPrefix(key, prefix)
			} else if path.Dir(strings.TrimSuffix(key, "/")) != name {
				continue
			}

			entry := model.FileEntry{Match: match, Name: entryName, Kind: model.FileKindFile, Size: int64(len(mockFileContent(value))), ModifiedAt: time.Unix(1700000000, 0).UTC()}

			entry.Mode = 0600
			if strings.HasSuffix(key, "/") {
				entry.Kind = model.FileKindDirectory
				entry.Mode = 0700
			}

			if mode, ok := record.FileModes[strings.TrimSuffix(key, "/")]; ok {
				entry.Mode = mode
			}

			result.Entries = append(result.Entries, entry)
		}

		sort.Slice(result.Entries, func(i, j int) bool { return result.Entries[i].Name < result.Entries[j].Name })

		result.BoundBrowserListing(request)

		if request.Operation == model.FileOperationSearch && len(result.Entries) > model.FileSearchResultLimit {
			result.Incomplete = true
			result.Entries = result.Entries[:model.FileSearchResultLimit]
		}

		return result, nil
	case model.FileOperationRead, model.FileOperationStat, model.FileOperationReadChunk:
		data = mockFileContent(data)

		if !exists && (!directory || request.Operation != model.FileOperationStat) {
			return result, fileError(model.FileNotFound, "File not found.")
		}

		result.Revision, result.Size = revision(data), int64(len(data))

		if request.Operation == model.FileOperationStat {
			kind, mode := model.FileKindFile, uint32(0600)
			if directory {
				kind, mode = model.FileKindDirectory, 0700
			}

			if saved, ok := record.FileModes[name]; ok {
				mode = saved
			}

			result.Entries = []model.FileEntry{{Name: path.Base(name), Kind: kind, Mode: mode, Size: result.Size, ModifiedAt: time.Unix(1700000000, 0).UTC()}}
		}

		if request.Revision != "" && request.Revision != result.Revision {
			return result, fileError(model.FileConflict, "File changed. Reload before reading.")
		}

		switch request.Operation {
		case model.FileOperationRead:
			result.Data = []byte(data)
		case model.FileOperationReadChunk:
			if request.Offset < 0 || request.Offset > int64(len(data)) {
				return result, fileError(model.FileInvalid, "Invalid file offset.")
			}

			result.Data = []byte(data[request.Offset:min(int64(len(data)), request.Offset+model.FileLimit)])
		}

		return result, nil
	case model.FileOperationWrite:
		expected := "absent"
		if exists {
			expected = revision(data)
		}

		if directory || request.Revision != expected {
			return result, fileError(model.FileConflict, "File changed or already exists. Reload before saving.")
		}

		if len(request.Data) > model.FileLimit || len(record.Files) >= 256 && !exists {
			return result, fileError(model.FileLimitExceeded, "Mock mode supports up to 256 files of 1 MiB each.")
		}

		if parent := path.Dir(name); parent != "." {
			if _, ok := record.Files[parent+"/"]; !ok {
				return result, fileError(model.FileNotFound, "Parent directory not found.")
			}
		}

		record.Files[name] = string(request.Data)
		if quotaEnforced(record) && diskUsage(record) > record.Deployment.Configuration.DiskMB*(1<<20) {
			return result, fileError(model.FileLimitExceeded, "Mock server's game-data allocation would be exceeded.")
		}

		result.Revision = revision(string(request.Data))
	case model.FileOperationMkdir:
		if exists || directory || len(record.Files) >= 256 {
			return result, fileError(model.FileConflict, "Directory already exists or mock file limit reached.")
		}

		if parent := path.Dir(name); parent != "." {
			if _, ok := record.Files[parent+"/"]; !ok {
				return result, fileError(model.FileNotFound, "Parent directory not found.")
			}
		}

		record.Files[name+"/"] = ""
	case model.FileOperationChmod:
		if name == "." || !exists && !directory || request.Mode > 0777 {
			return result, fileError(model.FileInvalid, "Select a file or folder and permissions between 000 and 777 (octal).")
		}

		if request.Recursive {
			if !directory {
				return result, fileError(model.FileInvalid, "Select a directory for recursive permissions.")
			}

			for key := range record.Files {
				if strings.HasPrefix(key, name+"/") {
					record.FileModes[strings.TrimSuffix(key, "/")] = request.Mode
				}
			}
		}

		record.FileModes[name] = request.Mode
	case model.FileOperationDelete:
		if request.ExpectedKind != "" && ((directory && request.ExpectedKind != model.FileKindDirectory) || (exists && request.ExpectedKind != model.FileKindFile)) {
			return result, fileError(model.FileConflict, "Entry type changed. Refresh and try again.")
		}

		if name == "." {
			return result, fileError(model.FileInvalid, "The server root cannot be deleted.")
		}

		if !exists && !directory {
			return result, fileError(model.FileNotFound, "File not found.")
		}

		if directory {
			for key := range record.Files {
				if strings.HasPrefix(key, name+"/") {
					delete(record.Files, key)
					delete(record.FileModes, strings.TrimSuffix(key, "/"))
				}
			}

			delete(record.Files, name+"/")
		} else {
			delete(record.Files, name)
		}

		delete(record.FileModes, name)
	case model.FileOperationRename, model.FileOperationCopy:
		destination, err := cleanPath(request.Destination)
		if err != nil {
			return result, err
		}

		if (!exists && !directory) || name == "." {
			return result, fileError(model.FileNotFound, "File or folder not found.")
		}

		if destination == name || strings.HasPrefix(destination, name+"/") {
			return result, fileError(model.FileInvalid, "Choose a destination outside the source folder.")
		}

		if _, ok := record.Files[destination]; ok || destination == "." {
			return result, fileError(model.FileConflict, "Destination already exists.")
		}

		if _, ok := record.Files[destination+"/"]; ok {
			return result, fileError(model.FileConflict, "Destination already exists.")
		}

		if parent := path.Dir(destination); parent != "." {
			if _, ok := record.Files[parent+"/"]; !ok {
				return result, fileError(model.FileNotFound, "Parent directory not found.")
			}
		}

		movedModes := make(map[string]uint32)

		for key, mode := range record.FileModes {
			if key == name || directory && strings.HasPrefix(key, name+"/") {
				movedModes[destination+strings.TrimPrefix(key, name)] = mode
				if request.Operation == model.FileOperationRename {
					delete(record.FileModes, key)
				}
			}
		}

		for key, mode := range movedModes {
			record.FileModes[key] = mode
		}

		if directory {
			moved := make(map[string]string)

			for key, value := range record.Files {
				if strings.HasPrefix(key, name+"/") {
					moved[destination+strings.TrimPrefix(key, name)] = value
					if request.Operation == model.FileOperationRename {
						delete(record.Files, key)
					}
				}
			}

			for key, value := range moved {
				record.Files[key] = value
			}
		} else {
			record.Files[destination] = data
			if request.Operation == model.FileOperationRename {
				delete(record.Files, name)
			}
		}
	case model.FileOperationCompress:
		if err := mockCompress(ctx, &record, request); err != nil {
			return result, err
		}
	default:
		return result, fileError(model.FileUnsupportedCapability, "This file operation is not simulated in mock mode. Use the text editor for small files.")
	}

	return result, r.db.WithContext(ctx).Save(&record).Error
}
