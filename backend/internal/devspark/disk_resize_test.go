//go:build !production

package devspark

import (
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

func TestDiskResizeReportsAccountingNotKernelQuota(t *testing.T) {
	r := newTestRuntime(t)
	d := deployment("spark", "game")
	d.Configuration.DiskMB = 16
	install(t, r, d)
	lifecycleAction(t, r, model.ServerActionStart, "start", "")

	check := func(want int64) {
		t.Helper()

		s := awaitIdle(t, r, "spark", "game")
		if s.RunningResources == nil || s.RunningResources.DiskMB == nil || *s.RunningResources.DiskMB != want || s.DiskQuotaEnforced {
			t.Fatalf("expected accounted disk %d without kernel quota, got %+v", want, s)
		}
	}
	check(16)

	d.Configuration.DiskMB = 8
	deploy(t, r, d)
	check(16)
	lifecycleAction(t, r, model.ServerActionRestart, "shrink", "")
	check(8)
}

func TestKeepReinstallRefusesOversizedWorldWithoutLosingInstall(t *testing.T) {
	r := newTestRuntime(t)
	d := deployment("spark", "game")
	d.Configuration.DiskMB = 16
	install(t, r, d)
	lifecycleAction(t, r, model.ServerActionStart, "start", "")
	awaitSuccess(t, r, "spark", "game")
	lifecycleAction(t, r, model.ServerActionStop, "stop", "")
	awaitSuccess(t, r, "spark", "game")

	// The world plus the installed server.jar exceeds the staged 1 MiB.
	world := strings.Repeat("w", 1<<20)
	upload := stageGameFile(t, r, "game", "world", world, int64(len(world)))
	uploadFileOp(t, r, model.FileOperationUploadCommit, upload)

	d.Configuration.DiskMB = 1
	deploy(t, r, d)
	lifecycleAction(t, r, model.ServerActionReinstall, "shrink", string(model.ReinstallKeep))

	if s := awaitIdle(t, r, "spark", "game"); s.OperationState != model.OperationFailed || !strings.Contains(s.Error, "disk allocation") || s.State != model.RuntimeStateStopped || s.ContainerAbsent {
		t.Fatalf("expected refusal with original stopped game intact: %+v", s)
	}

	q := model.FileRequest{ServerID: "game", Path: "world"}
	if got := uploadFileOp(t, r, model.FileOperationReadChunk, q); string(got.Data) != world {
		t.Fatal("refused reinstall changed the world")
	}

	d.Configuration.DiskMB = 16
	deploy(t, r, d)

	if s := awaitIdle(t, r, "spark", "game"); s.VerifiedDiskMB == nil || *s.VerifiedDiskMB != 16 {
		t.Fatalf("lost original accounted allocation: %+v", s)
	}

	lifecycleAction(t, r, model.ServerActionStart, "resume", "")

	if s := awaitSuccess(t, r, "spark", "game"); s.State != model.RuntimeStateRunning {
		t.Fatalf("could not resume original installation: %+v", s)
	}
}

func TestTransferChecksDestinationCapacity(t *testing.T) {
	r := newTestRuntime(t, "spark", "target")
	source := deployment("spark", "game")
	source.Configuration.DiskMB = 16
	install(t, r, source)

	const size = 1<<20 + 1

	begin := uploadFileOp(t, r, model.FileOperationUploadBegin, model.FileRequest{ServerID: "game", Path: "oversized", Revision: "absent", Size: size})
	q := model.FileRequest{ServerID: "game", Path: "oversized", UploadID: begin.UploadID, Data: make([]byte, 1<<20)}
	uploadFileOp(t, r, model.FileOperationUploadChunk, q)
	q.Offset, q.Data = 1<<20, []byte{1}
	uploadFileOp(t, r, model.FileOperationUploadChunk, q)
	q.Data = nil
	uploadFileOp(t, r, model.FileOperationUploadCommit, q)

	target := deployment("target", "game")
	target.Configuration.DiskMB = 1
	deploy(t, r, target)
	job := transferTestJob{t: t, runtime: r, id: "oversized", server: "game"}
	job.upload("spark", "target")

	if got := job.call("target", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateFailed || got.Error == "" {
		t.Fatalf("oversized import: %+v", got)
	}

	job.call("target", model.JobRequest{Operation: model.JobOperationDiscard})
	job.call("spark", model.JobRequest{Operation: model.JobOperationRelease})

	if got := uploadFileOp(t, r, model.FileOperationReadChunk, model.FileRequest{ServerID: "game", Path: "oversized", Offset: 1 << 20}); len(got.Data) != 1 || got.Data[0] != 1 {
		t.Fatal("source changed after failed transfer")
	}

	uploadFileOp(t, r, model.FileOperationDelete, model.FileRequest{ServerID: "game", Path: "oversized"})

	job.id = "fits"
	job.upload("spark", "target")

	if got := job.call("target", model.JobRequest{Operation: model.JobOperationImport}); got.State != model.JobStateImported {
		t.Fatalf("smaller import: %+v", got)
	}
}
