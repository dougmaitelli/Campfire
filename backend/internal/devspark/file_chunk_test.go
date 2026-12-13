//go:build !production

package devspark

import (
	"campfire/internal/shared/model"
	"testing"
)

func TestFileChunkHonorsRequestedCount(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))
	q := stageGameFile(t, r, "game", "world", "abcdef", 6)
	uploadFileOp(t, r, model.FileOperationUploadCommit, q)
	first := uploadFileOp(t, r, model.FileOperationReadChunk, model.FileRequest{ServerID: "game", Path: "world", Size: 2})

	second := uploadFileOp(t, r, model.FileOperationReadChunk, model.FileRequest{ServerID: "game", Path: "world", Size: 2, Offset: 2, Revision: first.Revision})
	if string(first.Data) != "ab" || string(second.Data) != "cd" || second.Revision != first.Revision {
		t.Fatalf("range responses: %+v, %+v", first, second)
	}
}
