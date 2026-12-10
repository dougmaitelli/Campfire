package sftp

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"campfire/internal/campfire/audit"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/model"
	"campfire/internal/shared/upload"

	"github.com/pkg/sftp"
)

type fileHandler struct {
	server       *Server
	ctx          context.Context
	id           string
	owner        resumeOwner
	authenticate sessionAuth
	writeHandles sync.Map // private per-connection FSTAT routing; see bindWriter
}

func (h *fileHandler) call(q model.FileRequest) (model.FileResult, error) {
	result, _, err := h.callAudited(q, "", false)
	return result, err
}

func (h *fileHandler) callAudited(q model.FileRequest, action audit.Action, hold bool) (result model.FileResult, record *fileAudit, err error) {
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()

	quiet := action == "" && (q.Operation == model.FileOperationList || q.Operation == model.FileOperationStat || q.Operation == model.FileOperationReadChunk || q.Operation == model.FileOperationUploadChunk)
	if action == "" {
		action = audit.ResourceAction("server.files.sftp", string(q.Operation))
	}

	record = h.newAudit(action)

	defer func() {
		if err != nil || !hold {
			if auditErr := record.finish(err, true); err == nil && auditErr != nil {
				err = sftp.ErrSSHFxFailure
			}
		}
	}()

	principal, err := h.authenticate(ctx)
	if err != nil {
		return model.FileResult{}, record, os.ErrPermission
	}

	record.actor(principal)

	if !quiet {
		if err := record.begin(); err != nil {
			return model.FileResult{}, record, sftp.ErrSSHFxFailure
		}
	}

	permissions, err := h.server.Auth.Access().ServerPermissions(ctx, principal, h.id)

	required := accessperm.File(q.Operation)
	if err != nil || required == "" || !slices.Contains(permissions, accessperm.ServerView) || !slices.Contains(permissions, required) {
		return model.FileResult{}, record, os.ErrPermission
	}

	for _, name := range []string{q.Path, q.Destination} {
		if strings.Contains(name, "\\") || strings.ContainsRune(name, 0) {
			return model.FileResult{}, record, os.ErrPermission
		}

		for _, part := range strings.Split(name, "/") {
			if part == ".." {
				return model.FileResult{}, record, os.ErrPermission
			}
		}
	}

	q.Path = strings.TrimPrefix(path.Clean("/"+q.Path), "/")
	if q.Path == "" {
		q.Path = "."
	}

	if q.Destination != "" {
		q.Destination = strings.TrimPrefix(path.Clean("/"+q.Destination), "/")
	}

	result, err = h.server.Deployment.Files(ctx, h.id, q)

	return result, record, safeError(err)
}

func (h *fileHandler) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	info, audit, err := h.callAudited(model.FileRequest{Operation: model.FileOperationStat, Path: r.Filepath}, "server.files.sftp.download", true)
	if err != nil {
		return nil, err
	}

	if len(info.Entries) != 1 || info.Entries[0].Kind != model.FileKindFile || info.Size < 0 || info.Size > model.FileTransferLimit {
		_ = audit.finish(sftp.ErrSSHFxFailure, false)
		return nil, sftp.ErrSSHFxFailure
	}

	return &remoteFile{handler: h, path: r.Filepath, revision: info.Revision, size: info.Size, audit: audit}, nil
}

func (h *fileHandler) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	flags := r.Pflags()
	if !flags.Write {
		return nil, sftp.ErrSSHFxOpUnsupported
	}

	name := r.Filepath

	key := h.resumeKey(name)
	table := &h.server.resumes

	saved, err := table.reserve(key)
	if err != nil {
		return nil, err
	}

	opened := false
	defer func() {
		if !opened {
			table.set(key, saved, false)
		}
	}()

	revision := "absent"

	info, err := h.call(model.FileRequest{Operation: model.FileOperationStat, Path: name})
	if err == nil {
		if flags.Excl {
			return nil, sftp.ErrSSHFxOpUnsupported
		}

		revision = info.Revision
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	if saved.upload != "" && !flags.Trunc {
		if flags.Excl || saved.revision != revision {
			return nil, sftp.ErrSSHFxFailure
		}
		// Validate the staging handle, current write permission and current size limit.
		if _, err := h.call(model.FileRequest{Operation: model.FileOperationUploadChunk, Path: name, UploadID: saved.upload, Offset: saved.size}); err != nil {
			return nil, err
		}

		f := &remoteFile{handler: h, path: name, upload: saved.upload, revision: revision, size: saved.size, floor: saved.size, modified: saved.modified, needHandleSize: revision == "absent" || info.Size != saved.size}
		if err := f.written.Add(0, saved.size); err != nil {
			return nil, err
		}

		opened = true

		return h.bindWriter(r, f), nil
	}

	if flags.Append || (revision != "absent" || saved.upload != "") && !flags.Trunc {
		return nil, sftp.ErrSSHFxOpUnsupported
	}

	if revision == "absent" && !flags.Creat {
		return nil, os.ErrNotExist
	}

	if saved.upload != "" {
		_, err := h.call(model.FileRequest{Operation: model.FileOperationUploadCancel, Path: r.Filepath, UploadID: saved.upload})
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}

		saved = checkpoint{}
		table.set(key, saved, true)
	}

	result, err := h.call(model.FileRequest{Operation: model.FileOperationUploadBegin, Path: r.Filepath, Revision: revision, Size: -1})
	if err != nil {
		return nil, err
	}

	opened = true

	return h.bindWriter(r, &remoteFile{handler: h, path: name, upload: result.UploadID, revision: revision, modified: time.Now()}), nil
}

func (h *fileHandler) Filecmd(r *sftp.Request) error {
	var operation model.FileOperation

	switch r.Method {
	case "Mkdir":
		operation = model.FileOperationMkdir
	case "Rename":
		operation = model.FileOperationRename
	case "Remove", "Rmdir":
		operation = model.FileOperationDelete
	default:
		return sftp.ErrSSHFxOpUnsupported
	}

	_, err := h.call(model.FileRequest{Operation: operation, Path: r.Filepath, Destination: r.Target})

	return err
}

func (h *fileHandler) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	operation := model.FileOperationStat
	if r.Method == "List" {
		operation = model.FileOperationList
	} else if r.Method != "Stat" && r.Method != "Lstat" {
		return nil, sftp.ErrSSHFxOpUnsupported
	}

	if strings.ContainsRune(r.Filepath, 0) {
		return h.writerStat(r)
	}

	result, err := h.call(model.FileRequest{Operation: operation, Path: r.Filepath})
	if err != nil {
		return nil, err
	}

	items := make(fileListing, 0, len(result.Entries))
	for _, item := range result.Entries {
		items = append(items, fileInfo{item})
	}

	return items, nil
}

type fileInfo struct{ model.FileEntry }

func (f fileInfo) Name() string { return f.FileEntry.Name }
func (f fileInfo) Size() int64  { return f.FileEntry.Size }
func (f fileInfo) Mode() fs.FileMode {
	if f.Kind == model.FileKindDirectory {
		return fs.ModeDir | 0700
	}

	if f.Kind == model.FileKindUnsupported {
		return fs.ModeIrregular
	}

	return 0600
}
func (f fileInfo) ModTime() time.Time { return f.ModifiedAt }
func (f fileInfo) IsDir() bool        { return f.Kind == model.FileKindDirectory }
func (f fileInfo) Sys() any           { return nil }

type fileListing []os.FileInfo

func (f fileListing) ListAt(items []os.FileInfo, offset int64) (int, error) {
	if offset < 0 {
		return 0, sftp.ErrSSHFxFailure
	}

	if offset >= int64(len(f)) {
		return 0, io.EOF
	}

	n := copy(items, f[offset:])
	if n < len(items) {
		return n, io.EOF
	}

	return n, nil
}

type remoteFile struct {
	mu                     sync.Mutex
	handler                *fileHandler
	path, revision, upload string
	size, floor            int64
	handleTag              string
	needHandleSize         bool
	interrupted            bool
	modified               time.Time
	writeAttempted         bool // a data write may have reached Spark, even on an RPC error
	audit                  *fileAudit
	coverage               readCoverage
	written                upload.Coverage
	failed, closed         bool
}

func (f *remoteFile) ReadAt(data []byte, offset int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.closed || offset < 0 {
		return 0, os.ErrInvalid
	}

	if len(data) == 0 {
		return 0, nil
	}

	read := 0
	for read < len(data) {
		// Speculative SFTP reads beyond EOF still authenticate against the live file.
		request := model.FileRequest{Operation: model.FileOperationReadChunk, Path: f.path, Revision: f.revision, Offset: min(offset, f.size), Size: int64(min(len(data)-read, model.FileLimit))}
		result, err := f.handler.call(request)
		if err != nil {
			f.failed = true
			return read, err
		}

		if !result.ValidReadChunk(&request, f.size) {
			f.failed = true
			return read, sftp.ErrSSHFxFailure
		}
		if len(result.Data) == 0 {
			return read, io.EOF
		}

		n := copy(data[read:], result.Data)
		f.coverage.add(offset, offset+int64(n))
		read += n
		offset += int64(n)
	}

	return read, nil
}

func (f *remoteFile) WriteAt(data []byte, offset int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.needHandleSize {
		return 0, sftp.ErrSSHFxFailure
	}

	if f.closed || f.failed || offset < f.floor {
		f.failed = true
		return 0, os.ErrInvalid
	}

	written := 0

	for len(data) > 0 {
		count := min(len(data), model.FileLimit)

		f.writeAttempted = true

		_, err := f.handler.call(model.FileRequest{Operation: model.FileOperationUploadChunk, Path: f.path, UploadID: f.upload, Offset: offset, Data: data[:count]})
		if err != nil {
			f.failed = true
			return written, err
		}

		if err := f.written.Add(offset, offset+int64(count)); err != nil {
			f.failed = true
			return written, err
		}

		f.size = max(f.size, offset+int64(count))
		f.modified = time.Now()
		written += count
		offset += int64(count)
		data = data[count:]
	}

	return written, nil
}

func (f *remoteFile) TransferError(_ error) { f.mu.Lock(); f.interrupted = true; f.mu.Unlock() }

func (f *remoteFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.closed {
		return nil
	}

	f.closed = true
	if f.upload == "" {
		return f.audit.finish(nil, !f.failed && !f.interrupted && f.coverage.complete(f.size))
	}

	f.handler.writeHandles.Delete(f.handleTag)
	table := &f.handler.server.resumes
	key := f.handler.resumeKey(f.path)

	saved := checkpoint{}
	defer func() { table.set(key, saved, false) }()
	// No data was sent on this resume handle. A locally rejected offset or
	// an immediate close must not cancel, renew or publish the checkpoint.
	if f.floor > 0 && !f.writeAttempted {
		saved = checkpoint{upload: f.upload, revision: f.revision, size: f.floor, modified: f.modified}
		return sftp.ErrSSHFxFailure
	}

	complete := f.written.Complete(f.size)
	if f.interrupted && !f.failed && complete && f.size > 0 {
		saved = checkpoint{upload: f.upload, revision: f.revision, size: f.size, modified: f.modified}
		if saved.valid(time.Now()) {
			return nil
		}
	}

	operation := model.FileOperationUploadCommit
	if f.failed || f.interrupted || !complete {
		operation = model.FileOperationUploadCancel
	}

	_, err := f.handler.call(model.FileRequest{Operation: operation, Path: f.path, UploadID: f.upload})
	if err != nil {
		_, _ = f.handler.call(model.FileRequest{Operation: model.FileOperationUploadCancel, Path: f.path, UploadID: f.upload})
	}

	if err == nil && operation == model.FileOperationUploadCancel {
		return sftp.ErrSSHFxFailure
	}

	return err
}
