package service

import (
	"testing"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func TestArchiveChunksReadCheckpointsWithoutDeploymentInputs(t *testing.T) {
	t.Run("copy", func(t *testing.T) {
		f, copies, _ := newCopyFixture(t)

		target, err := copies.Create(t.Context(), f.server.ID, model.ServerConfiguration{SparkID: "target"}, 1, true, true, nil)
		if err != nil {
			t.Fatal(err)
		}

		job := copyJob(t, copies, target.ID)
		checkChunkReads(t, f, copies.Store.Jobs(), copies.JobHandler(), job.ID)
	})
	t.Run("transfer", func(t *testing.T) {
		f := newTransferFixture(t)

		job, err := f.service.Begin(t.Context(), f.server.ID, "target", f.ports)
		if err != nil {
			t.Fatal(err)
		}

		checkChunkReads(t, f, f.service.Store.Jobs(), f.service.JobHandler(), job.ID)
	})
}

func checkChunkReads(t *testing.T, f *transferFixture, jobs *repository.JobRepository, handler JobHandler, id string) {
	t.Helper()
	claimJob(t, jobs, id)

	reads := make(map[string]int)

	if err := f.db.ORM().Callback().Query().After("gorm:query").Register("test:chunk-reads", func(tx *gorm.DB) {
		reads[tx.Statement.Table]++
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(10 * time.Second)
	chunks := 0

	for time.Now().Before(deadline) {
		job, err := jobs.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}

		clear(reads)

		wait, err := handler.Step(t.Context(), job)
		if err != nil {
			t.Fatal(job.Step, err)
		}

		if job.Step == model.JobPreparing && (reads["servers"] == 0 || reads["embers"] == 0) {
			t.Fatal("preparation did not load deployment inputs", reads)
		}

		if job.Step == model.JobCopying {
			if reads["server_jobs"] == 0 || reads["servers"] != 0 || reads["embers"] != 0 || reads["sparks"] != 0 {
				t.Fatalf("chunk at %d: expected only checkpoint reads, got %v", job.TransferredBytes, reads)
			}

			updated, err := jobs.Get(t.Context(), id)
			if err != nil || updated.TransferredBytes <= job.TransferredBytes || updated.Attempt != job.Attempt {
				t.Fatal("chunk did not advance within the current attempt", err)
			}

			chunks++
			if chunks == 2 {
				return
			}
		}

		if wait {
			time.Sleep(10 * time.Millisecond)
		}
	}

	t.Fatal("did not transfer two archive chunks")
}
