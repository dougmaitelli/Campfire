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
}

func (h *fileHandler) call(q model.FileRequest) (model.FileResult, error) {
	result, _, err := h.callAudited(q, "", false)
	return result, err
}

func (h *fileHandler) callAudited(q model.FileRequest, action model.AuditAction, hold bool) (result model.FileResult, audit *fileAudit, err error) {
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()

	quiet := action == "" && (q.Operation == model.FileOperationList || q.Operation == model.FileOperationStat || q.Operation == model.FileOperationReadChunk || q.Operation == model.FileOperationUploadChunk)
	if action == "" {
		action = model.ResourceAuditAction("server.files.sftp", string(q.Operation))
	}

	audit = h.newAudit(action)

	defer func() {
		if err != nil || !hold {
			if auditErr := audit.finish(err, true); err == nil && auditErr != nil {
				err = sftp.ErrSSHFxFailure
			}
		}
	}()

	principal, err := h.authenticate(ctx)
	if err != nil {
		return model.FileResult{}, audit, os.ErrPermission
	}

	audit.actor(principal)

	if !quiet {
		if err := audit.begin(); err != nil {
			return model.FileResult{}, audit, sftp.ErrSSHFxFailure
		}
	}

	permissions, err := h.server.Auth.Access().ServerPermissions(ctx, principal, h.id)

	required := accessperm.File(q.Operation)
	if err != nil || required == "" || !slices.Contains(permissions, accessperm.ServerView) || !slices.Contains(permissions, required) {
		return model.FileResult{}, audit, os.ErrPermission
	}

	for _, name := range []string{q.Path, q.Destination} {
		if strings.Contains(name, "\\") || strings.ContainsRune(name, 0) {
			return model.FileResult{}, audit, os.ErrPermission
		}

		for _, part := range strings.Split(name, "/") {
			if part == ".." {
				return model.FileResult{}, audit, os.ErrPermission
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

	return result, audit, safeError(err)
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

	name, resuming := strings.CutPrefix(r.Filepath, resumePrefix)
	if resuming && (flags.Trunc || flags.Excl || name == "") {
		return nil, sftp.ErrSSHFxOpUnsupported
	}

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

	if resuming {
		if saved.upload == "" {
			return nil, os.ErrNotExist
		}

		if saved.revision != revision {
			return nil, sftp.ErrSSHFxFailure
		}
		// Validate the staging handle, current write permission and current size limit.
		if _, err := h.call(model.FileRequest{Operation: model.FileOperationUploadChunk, Path: name, UploadID: saved.upload, Offset: saved.size}); err != nil {
			return nil, err
		}

		f := &remoteFile{handler: h, path: name, upload: saved.upload, revision: revision, size: saved.size, floor: saved.size}
		if err := f.written.Add(0, saved.size); err != nil {
			return nil, err
		}

		opened = true

		return f, nil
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

	return &remoteFile{handler: h, path: r.Filepath, upload: result.UploadID, revision: revision}, nil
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

	name, alias := strings.CutPrefix(r.Filepath, resumePrefix)
	if alias && operation != model.FileOperationStat {
		return nil, sftp.ErrSSHFxOpUnsupported
	}

	result, err := h.call(model.FileRequest{Operation: operation, Path: name})
	if alias && (err == nil || errors.Is(err, os.ErrNotExist)) {
		c, ok := h.server.resumes.peek(h.resumeKey(name))
		if ok && ((err == nil && result.Revision == c.revision) || (errors.Is(err, os.ErrNotExist) && c.revision == "absent")) {
			return fileListing{fileInfo{model.FileEntry{Name: path.Base(name), Kind: model.FileKindFile, Size: c.size}}}, nil
		}

		return nil, os.ErrNotExist
	}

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
	interrupted            bool
	lastWrite              time.Time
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
		result, err := f.handler.call(model.FileRequest{Operation: model.FileOperationReadChunk, Path: f.path, Revision: f.revision, Offset: min(offset, f.size), Size: int64(min(len(data)-read, model.FileLimit))})
		if err != nil {
			f.failed = true
			return read, err
		}

		if len(result.Data) == 0 {
			if offset < f.size {
				f.failed = true
			}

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

	if f.closed || f.failed || offset < f.floor {
		f.failed = true
		return 0, os.ErrInvalid
	}

	written := 0

	for len(data) > 0 {
		count := min(len(data), model.FileLimit)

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
		f.lastWrite = time.Now()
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

	table := &f.handler.server.resumes
	key := f.handler.resumeKey(f.path)

	saved := checkpoint{}
	defer func() { table.set(key, saved, false) }()
	// Some clients open a resume handle, discover a local size mismatch and
	// immediately close it. That must not publish the old partial file.
	if f.floor > 0 && f.lastWrite.IsZero() && !f.failed {
		saved, _ = table.peek(key)
		return sftp.ErrSSHFxFailure
	}

	complete := f.written.Complete(f.size)
	if f.interrupted && !f.failed && complete && f.size > 0 {
		saved = checkpoint{upload: f.upload, revision: f.revision, size: f.size, expires: f.lastWrite.Add(time.Hour)}
		if time.Now().Before(saved.expires) {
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
