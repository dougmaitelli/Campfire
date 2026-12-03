//go:build e2e && !production

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"path"
	"sort"
	"strings"

	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/archivemanifest"
)

// Console uses the real SSE endpoint and delivers new output after commands.
func (r *runtime) Console(ctx context.Context, _ string, id string, emit func(model.ConsoleEvent) error) error {
	offset := 0
	ready := false
	for {
		r.mu.Lock()
		logs, updates := r.statuses[id].Logs, r.updates
		r.mu.Unlock()
		if len(logs) > offset {
			if err := emit(model.ConsoleEvent{Content: logs[offset:]}); err != nil {
				return err
			}
			offset = len(logs)
		}
		if !ready {
			if err := emit(model.ConsoleEvent{Ready: true}); err != nil {
				return err
			}
			ready = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-updates:
		}
	}
}

func revision(contents string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(contents))) }

// Files keeps fixture edits in memory and enforces the same revision contract as Spark.
func (r *runtime) Files(ctx context.Context, _ string, input model.FileRequest) (model.FileResult, error) {
	run := func() (model.FileResult, error) { return r.fixtureFiles(ctx, input) }
	if input.Operation == model.FileOperationDiskUsage {
		return r.folderSizes.Measure(ctx, input, run)
	}
	result, err := run()
	r.folderSizes.After(input, &result, err)
	return result, err
}
func (r *runtime) fixtureFiles(ctx context.Context, input model.FileRequest) (model.FileResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := model.FileResult{ServerID: input.ServerID, Path: input.Path}
	if input.Operation.IsBackupUpload() {
		return r.importBackup(ctx, input)
	}
	files := r.files[input.ServerID]
	if r.fileModes == nil {
		r.fileModes = make(map[string]map[string]uint32)
	}

	if r.fileModes[input.ServerID] == nil {
		r.fileModes[input.ServerID] = make(map[string]uint32)
	}

	modes := r.fileModes[input.ServerID]
	name := path.Clean(input.Path)
	switch input.Operation {
	case "upload.begin":
		expected := "absent"
		if contents, exists := files[name]; exists {
			expected = revision(contents)
		}

		_, directory := files[name+"/"]
		if directory || input.Revision != expected {
			return result, &model.FileError{Code: model.FileConflict, Message: "Destination changed or already exists."}
		}

		if r.uploads == nil {
			r.uploads = make(map[string]*uploadFixture)
		}

		result.UploadID = rand.Text()
		r.uploads[result.UploadID] = &uploadFixture{serverID: input.ServerID, path: name, size: input.Size, revision: expected}
	case "upload.chunk", "upload.commit", "upload.cancel":
		upload := r.uploads[input.UploadID]
		if upload == nil || upload.serverID != input.ServerID || upload.path != name {
			return result, &model.FileError{Code: model.FileInvalid, Message: "Upload session not found."}
		}

		switch input.Operation {
		case "upload.chunk":
			if input.Offset != int64(len(upload.data)) || input.Offset+int64(len(input.Data)) > upload.size {
				return result, &model.FileError{Code: model.FileInvalid, Message: "Invalid upload offset or size."}
			}

			upload.data = append(upload.data, input.Data...)
		case "upload.commit":
			if int64(len(upload.data)) != upload.size {
				return result, &model.FileError{Code: model.FileInvalid, Message: "Upload is incomplete."}
			}

			expected := "absent"
			if contents, exists := files[name]; exists {
				expected = revision(contents)
			}

			_, directory := files[name+"/"]
			if directory || expected != upload.revision {
				return result, &model.FileError{Code: model.FileConflict, Message: "Destination changed during upload."}
			}

			files[name] = string(upload.data)

			delete(r.uploads, input.UploadID)
		case "upload.cancel":
			delete(r.uploads, input.UploadID)
		}
	case "backup.list":
		result.Entries = r.backups[input.ServerID]
	case "backup.read":
		data, exists := r.archives[input.ServerID+"/"+input.Path]
		if !exists || input.Offset < 0 || input.Offset > int64(len(data)) {
			return result, &model.FileError{Code: model.FileNotFound, Message: "Backup not found."}
		}
		result.Size = int64(len(data))
		result.Data = data[input.Offset:min(int64(len(data)), input.Offset+model.FileLimit)]
	case "backup.delete":
		delete(r.archives, input.ServerID+"/"+input.Path)
		entries := r.backups[input.ServerID]
		for index, entry := range entries {
			if entry.Name == input.Path {
				r.backups[input.ServerID] = append(entries[:index], entries[index+1:]...)
				break
			}
		}
	case model.FileOperationDiskUsage:
		return devfixture.DiskUsage(ctx, input, files, modes, fixed, func(s string) int64 { return int64(len(s)) })
	case model.FileOperationChecksum, model.FileOperationArchiveBrowse:
		contents, ok := files[name]
		if !ok {
			return result, &model.FileError{Code: model.FileNotFound, Message: "File not found."}
		}
		if input.Operation == model.FileOperationChecksum {
			result.SHA256 = revision(contents)
			return result, nil
		}
		entries, err := archivemanifest.List(ctx, strings.NewReader(contents), int64(len(contents)), name)
		result.Entries = entries
		return result, err
	case "list", "search":
		prefix := ""
		if name != "." {
			prefix = name + "/"
		}
		result.Entries = []model.FileEntry{}
		var budget model.ContentSearchBudget
		query := strings.ToLower(input.Query)
		for filename, contents := range files {
			if !strings.HasPrefix(filename, prefix) {
				continue
			}
			var match *model.FileContentMatch
			child := strings.TrimPrefix(filename, prefix)
			directory := strings.HasSuffix(child, "/")
			child = strings.TrimSuffix(child, "/")
			if input.Operation == model.FileOperationSearch {
				if model.FolderDepth(path.Dir(filename)) > model.MaxFolderDepth {
					result.Incomplete = true
					continue
				}
				if directory {
					continue
				}
				if input.SearchContents {
					var partial bool
					match, partial = budget.Match(contents, query)
					result.Incomplete = result.Incomplete || partial
					if match == nil {
						continue
					}
				} else if !strings.Contains(strings.ToLower(path.Base(child)), query) {
					continue
				}
			} else if child == "" || strings.Contains(child, "/") {
				continue
			}
			kind := model.FileKindFile
			if directory {
				kind = model.FileKindDirectory
			}
			mode, ok := modes[filename]
			if !ok {
				mode = 0644
				if directory {
					mode = 0755
				}
			}

			result.Entries = append(result.Entries, model.FileEntry{Match: match, Name: child, Kind: kind, Mode: mode, Size: int64(len(contents)), ModifiedAt: fixed})
		}
		sort.Slice(result.Entries, func(i, j int) bool { return result.Entries[i].Name < result.Entries[j].Name })
		result.BoundBrowserListing(input)
		if input.Operation == model.FileOperationSearch && len(result.Entries) > model.FileSearchResultLimit {
			result.Incomplete = true
			result.Entries = result.Entries[:model.FileSearchResultLimit]
		}
	case model.FileOperationDelete:
		_, dir := files[name+"/"]
		_, file := files[name]
		if name == "." || (!file && !dir) {
			return result, &model.FileError{Code: model.FileNotFound, Message: "File not found."}
		}
		if input.ExpectedKind != "" && (dir && input.ExpectedKind != model.FileKindDirectory || file && input.ExpectedKind != model.FileKindFile) {
			return result, &model.FileError{Code: model.FileConflict, Message: "Entry type changed."}
		}
		for key := range files {
			if key == name || dir && strings.HasPrefix(key, name+"/") {
				delete(files, key)
				delete(modes, strings.TrimSuffix(key, "/"))
			}
		}
	case model.FileOperationRename, model.FileOperationCopy:
		destination := path.Clean(input.Destination)
		if name == "." || destination == "." || destination == name || strings.HasPrefix(destination, name+"/") {
			return result, &model.FileError{Code: model.FileInvalid, Message: "Invalid move destination."}
		}

		if _, exists := files[destination]; exists {
			return result, &model.FileError{Code: model.FileConflict, Message: "Destination already exists."}
		}

		if _, exists := files[destination+"/"]; exists {
			return result, &model.FileError{Code: model.FileConflict, Message: "Destination already exists."}
		}

		_, directory := files[name+"/"]
		if directory {
			name += "/"
			destination += "/"
		}

		if _, exists := files[name]; !exists {
			return result, &model.FileError{Code: model.FileNotFound, Message: "File not found."}
		}

		for filename, contents := range files {
			if filename != name && !(directory && strings.HasPrefix(filename, name)) {
				continue
			}

			target := destination + strings.TrimPrefix(filename, name)
			files[target] = contents
			if input.Operation == model.FileOperationRename {
				delete(files, filename)
			}
			if mode, exists := modes[filename]; exists {
				modes[target] = mode
				if input.Operation == model.FileOperationRename {
					delete(modes, filename)
				}
			}
		}

		result.Path = input.Destination
	case "chmod":
		if _, directory := files[name+"/"]; directory {
			name += "/"
		}

		if _, exists := files[name]; !exists || input.Mode > 0777 {
			return result, &model.FileError{Code: model.FileInvalid, Message: "Invalid permissions or file."}
		}

		if input.Recursive {
			if !strings.HasSuffix(name, "/") || name == "/" {
				return result, &model.FileError{Code: model.FileInvalid, Message: "Select a directory for recursive permissions."}
			}
			for key := range files {
				if strings.HasPrefix(key, name) {
					modes[key] = input.Mode
				}
			}
		}
		modes[name] = input.Mode
	case "stat":
		contents, exists := files[name]

		_, directory := files[name+"/"]
		directory = directory || name == "."
		if !exists && !directory {
			return result, &model.FileError{Code: model.FileNotFound, Message: "File not found."}
		}

		kind := model.FileKindFile
		if directory {
			kind = model.FileKindDirectory
		}

		result.Revision, result.Size = revision(contents), int64(len(contents))
		result.Entries = []model.FileEntry{{Name: path.Base(name), Kind: kind, Mode: 0600, Size: result.Size, ModifiedAt: fixed}}
	case "read":
		contents, exists := files[name]
		if !exists {
			return result, &model.FileError{Code: model.FileNotFound, Message: "File not found."}
		}
		result.Data, result.Revision, result.Size = []byte(contents), revision(contents), int64(len(contents))
	case "write":
		contents, exists := files[name]
		if !exists || input.Revision != revision(contents) {
			return result, &model.FileError{Code: model.FileConflict, Message: "The file changed; reopen it before saving."}
		}
		files[name] = string(input.Data)
		result.Revision = revision(files[name])
	default:
		return result, &model.FileError{Code: model.FileInvalid, Message: "This operation is not provided by the browser-test fixture."}
	}
	return result, nil
}
