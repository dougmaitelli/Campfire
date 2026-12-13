//go:build !production

package devspark

import (
	"campfire/internal/shared/model"
	"testing"
)

func TestExtractArchiveRoundTrip(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))
	q := stageGameFile(t, r, "game", "save.dat", "\xff\x00data", 6)
	uploadFileOp(t, r, model.FileOperationUploadCommit, q)
	uploadFileOp(t, r, model.FileOperationCompress, model.FileRequest{ServerID: "game", Path: "save.dat", Destination: "save.zip"})
	uploadFileOp(t, r, model.FileOperationExtract, model.FileRequest{ServerID: "game", Path: "save.zip", Destination: "unpacked"})

	got := uploadFileOp(t, r, model.FileOperationReadChunk, model.FileRequest{ServerID: "game", Path: "unpacked/save.dat"})
	if string(got.Data) != "\xff\x00data" {
		t.Fatalf("extracted save: %x", got.Data)
	}
}
