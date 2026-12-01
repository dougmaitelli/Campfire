package sftp

import (
	"crypto/rand"
	"os"
	"path"

	"campfire/internal/shared/model"

	"github.com/pkg/sftp"
)

// pkg/sftp v1 converts FSTAT into a synthetic Stat request using the open
// request's saved Filepath, discarding the wire handle. Tag that request after
// a successful open; remoteFile retains the actual target. The tag is never
// sent to the client or Spark, and cannot be a valid filesystem path.
func (h *fileHandler) bindWriter(r *sftp.Request, f *remoteFile) *remoteFile {
	f.handleTag = "/\x00" + rand.Text()
	h.writeHandles.Store(f.handleTag, f)
	r.Filepath = f.handleTag

	return f
}

func (h *fileHandler) writerStat(r *sftp.Request) (sftp.ListerAt, error) {
	// Wire path requests have a cancellable context. Only pkg/sftp's synthetic
	// FSTAT lacks one; even a direct STAT containing a tagged path is rejected.
	if r.Method != "Stat" || r.Context().Done() != nil {
		return nil, os.ErrPermission
	}

	item, ok := h.writeHandles.Load(r.Filepath)
	if !ok {
		return nil, os.ErrNotExist
	}

	f, ok := item.(*remoteFile)
	if !ok {
		return nil, os.ErrInvalid
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.closed || f.failed {
		return nil, os.ErrInvalid
	}

	if _, err := h.call(model.FileRequest{Operation: model.FileOperationUploadChunk, Path: f.path, UploadID: f.upload, Offset: f.size}); err != nil {
		return nil, err
	}

	f.needHandleSize = false

	return fileListing{fileInfo{model.FileEntry{Name: path.Base(f.path), Kind: model.FileKindFile, Size: f.size, ModifiedAt: f.modified}}}, nil
}
