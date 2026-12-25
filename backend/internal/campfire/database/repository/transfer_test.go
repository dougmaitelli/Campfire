package repository_test

import (
	"errors"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

func TestTransferCheckpointDistinguishesOmittedAndZeroValues(t *testing.T) {
	db, _, _ := authStore(t)
	store := repository.NewTransferRepository(db.ORM())
	ctx := t.Context()

	job := database.ServerJob{
		ID: "transfer", Type: model.JobTransfer, Status: model.JobRunning, Step: model.JobPreparing, Attempt: 2,
		SourceServerID: "server", TargetServerID: "server", SourceSparkID: "source", TargetSparkID: "target",
		Data: `{"source_disk_mb":64}`, Error: "retry", TransferredBytes: 12, TotalBytes: 24, Digest: "old",
	}
	if err := store.Jobs().Create(ctx, &job); err != nil {
		t.Fatal(err)
	}

	if err := store.Advance(ctx, job.ID, model.TransferPhaseQueued, repository.TransferCheckpoint{Phase: model.TransferPhaseExporting, TargetRevision: new("revision"), Error: new("")}); err != nil {
		t.Fatal(err)
	}

	exporting, err := store.Jobs().Get(ctx, job.ID)
	if err != nil || exporting.Step != model.JobExporting || exporting.Error != "" || exporting.TransferredBytes != 12 || exporting.TotalBytes != 24 || exporting.Digest != "old" {
		t.Fatal("deployment checkpoint lost progress or retained the error", exporting, err)
	}

	if err := store.Advance(ctx, job.ID, model.TransferPhaseExporting, repository.TransferCheckpoint{Phase: model.TransferPhaseCopying, Offset: new(int64), Archive: &repository.TransferArchive{}}); err != nil {
		t.Fatal(err)
	}

	copying, err := store.Jobs().Get(ctx, job.ID)
	if err != nil || copying.Step != model.JobCopying || copying.TransferredBytes != 0 || copying.TotalBytes != 0 || copying.Digest != "" || copying.Attempt != 2 {
		t.Fatal("new archive did not reset progress within the same attempt", copying, err)
	}

	data, err := copying.TransferData()
	if err != nil || data.TargetRevision != "revision" || data.SourceDiskMB != 64 {
		t.Fatal("checkpoint lost placement data", data, err)
	}
}

func TestTransferCheckpointRejectsStalePhaseAttemptAndCancellation(t *testing.T) {
	db, _, _ := authStore(t)
	store := repository.NewTransferRepository(db.ORM())
	ctx := t.Context()

	job := database.ServerJob{
		ID: "transfer", Type: model.JobTransfer, Status: model.JobRunning, Step: model.JobCopying, Attempt: 1,
		SourceServerID: "server", TargetServerID: "server", SourceSparkID: "source", TargetSparkID: "target", TotalBytes: 24,
	}
	if err := store.Jobs().Create(ctx, &job); err != nil {
		t.Fatal(err)
	}

	if err := store.Advance(ctx, job.ID, model.TransferPhaseCopying, repository.TransferCheckpoint{Phase: "unknown"}); !errors.Is(err, repository.ErrJobState) {
		t.Fatal("unknown phase advanced to cleanup", err)
	}

	if err := store.Advance(ctx, job.ID, model.TransferPhaseCopying, repository.TransferCheckpoint{Phase: model.TransferPhaseFailed, ResumePhase: "unknown"}); !errors.Is(err, repository.ErrJobState) {
		t.Fatal("unknown resume phase advanced to cleanup", err)
	}

	progress := repository.TransferCheckpoint{Offset: new(int64(12))}
	if err := store.Advance(ctx, job.ID, model.TransferPhaseExporting, progress); !errors.Is(err, repository.ErrJobState) {
		t.Fatal("accepted wrong phase", err)
	}

	if err := store.Advance(ctx, job.ID, model.TransferPhaseCopying, repository.TransferCheckpoint{Phase: model.TransferPhaseImporting}); err != nil {
		t.Fatal(err)
	}

	failure := repository.TransferCheckpoint{Phase: model.TransferPhaseFailed, ResumePhase: model.TransferPhaseCopying, Error: new("checksum mismatch")}
	if err := store.Advance(ctx, job.ID, model.TransferPhaseImporting, failure); err != nil {
		t.Fatal(err)
	}

	failed, err := store.Jobs().Get(ctx, job.ID)
	if err != nil || failed.Status != model.JobFailed || failed.Step != model.JobCopying || failed.Error != "checksum mismatch" {
		t.Fatal("failure lost the recovery checkpoint", failed, err)
	}

	if err := store.Retry(ctx, job.ID); err != nil {
		t.Fatal(err)
	}

	if err := store.Advance(repository.WithJobCheckpoint(ctx, job), job.ID, model.TransferPhaseCopying, progress); !errors.Is(err, repository.ErrJobState) {
		t.Fatal("accepted previous attempt", err)
	}

	retried, err := store.Jobs().Get(ctx, job.ID)
	if err != nil || retried.Attempt != 2 || retried.Step != model.JobCopying || retried.TransferredBytes != 0 {
		t.Fatal("retry changed progress", retried, err)
	}

	if err := store.Cancel(ctx, job.ID); err != nil {
		t.Fatal(err)
	}

	if err := store.Advance(repository.WithJobCheckpoint(ctx, retried), job.ID, model.TransferPhaseCopying, progress); !errors.Is(err, repository.ErrJobState) {
		t.Fatal("late acknowledgement overwrote cancellation", err)
	}

	if err := store.Advance(ctx, job.ID, model.TransferPhaseCancelling, repository.TransferCheckpoint{Phase: model.TransferPhaseCancelled}); err != nil {
		t.Fatal(err)
	}

	cancelled, err := store.Jobs().Get(ctx, job.ID)
	if err != nil || cancelled.Status != model.JobCancelled || cancelled.FinishedAt == nil || cancelled.TransferredBytes != 0 {
		t.Fatal("cancellation did not finish at the last checkpoint", cancelled, err)
	}
}
