package repository

import (
	"context"
	"encoding/json"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

// TransferRepository owns durable transfer history and atomic reservations.
type TransferRepository struct {
	db        *gorm.DB
	publisher *EventPublisher
}

// Jobs returns the shared checkpoint repository.
func (r *TransferRepository) Jobs() *JobRepository { return NewJobRepository(r.db, r.publisher) }

// NewTransferRepository creates a transfer repository.
func NewTransferRepository(db *gorm.DB, publishers ...*EventPublisher) *TransferRepository {
	return &TransferRepository{db: db, publisher: eventPublisher(db, publishers)}
}

func transferRecord(id string, c model.ServerConfiguration) database.Server {
	return database.Server{ID: id, SparkID: c.SparkID, CPULimit: c.CPULimit, MemoryMB: c.MemoryMB, DiskMB: c.DiskMB, Ports: c.Ports}
}

func activeTransfer(tx *gorm.DB, serverID string) error {
	var pending int64
	if err := tx.Model(&database.Server{}).Where("id = ? AND deletion_pending = ?", serverID, true).Count(&pending).Error; err != nil {
		return err
	}

	if pending != 0 {
		return ErrServerDeleting
	}

	if err := guardJob(tx, serverID); err != nil {
		return err
	}

	return nil
}

// Guard rejects mutations during an active transfer or copy.
func (r *TransferRepository) Guard(ctx context.Context, serverID string) error {
	return activeTransfer(r.db.WithContext(ctx), serverID)
}

// Create reserves destination capacity and freezes the validated configuration
// and definition revision atomically, including against other panel processes.
func (r *TransferRepository) Create(ctx context.Context, transfer model.TransferWork, expectedReceipt, expectedEmberRevision string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := activeTransfer(tx, transfer.ServerID); err != nil {
			return err
		}

		server, ember, err := NewServerRepository(tx).getWithEmber(ctx, transfer.ServerID)
		if err != nil {
			return err
		}

		if server.EmberHash != expectedReceipt || server.EmberReviewRequired || !model.SameRuntimeConfiguration(server.ServerConfiguration, transfer.SourceConfiguration) {
			return ErrJobState
		}

		if model.EmberHash(ember) != expectedEmberRevision {
			return ErrJobState
		}

		var target database.Spark
		if err := tx.Where("id = ? AND disabled = ?", transfer.TargetSparkID, false).Take(&target).Error; err != nil {
			return ErrServerPlacement
		}

		servers, err := reservedServers(tx, target.ID, transfer.ServerID)
		if err != nil {
			return err
		}

		if err := checkReservations(target, append(servers, transferRecord(transfer.ServerID, transfer.TargetConfiguration))); err != nil {
			return err
		}

		jobData := model.TransferJobData{SourcePorts: transfer.SourceConfiguration.Ports, TargetPorts: transfer.TargetConfiguration.Ports}
		if held := server.RetainedReservation; held != nil && held.DiskMB > server.DiskMB {
			jobData.SourceDiskMB = held.DiskMB
		}

		data, err := json.Marshal(jobData)
		if err != nil {
			return err
		}

		job := database.ServerJob{ID: transfer.ID, Type: model.JobTransfer, SourceServerID: transfer.ServerID, TargetServerID: transfer.ServerID, SourceSparkID: transfer.SourceSparkID, TargetSparkID: transfer.TargetSparkID, Data: string(data), Status: model.JobPending, Step: model.JobPreparing, Attempt: 1, CreatedAt: transfer.CreatedAt, UpdatedAt: transfer.UpdatedAt}

		return NewJobRepository(tx, r.publisher).Create(ctx, &job)
	})
}

// Get includes both placements for recovery, even after preparation.
func (r *TransferRepository) Get(ctx context.Context, id string) (model.TransferWork, error) {
	return r.get(ctx, id, true)
}

// ForStep loads both configurations only when staging deployments. Commit
// resolves placements independently inside the reservation transaction.
func (r *TransferRepository) ForStep(ctx context.Context, id string) (model.TransferWork, error) {
	return r.get(ctx, id, false)
}

func (r *TransferRepository) get(ctx context.Context, id string, includePlacement bool) (model.TransferWork, error) {
	store := r.Jobs()

	job, err := store.Get(ctx, id)
	if err != nil {
		return model.TransferWork{}, err
	}

	if job.Type != model.JobTransfer {
		return model.TransferWork{}, ErrAccessNotFound
	}

	return store.transferWork(ctx, job, includePlacement)
}

// TransferArchive records the source export's size and digest together.
type TransferArchive struct {
	Size   int64
	Digest string
}

// TransferCheckpoint updates only the supplied fields. A nil Offset retains
// progress; an explicit zero restarts it without changing the job attempt.
type TransferCheckpoint struct {
	Phase          model.TransferPhase
	ResumePhase    model.TransferPhase
	Archive        *TransferArchive
	Offset         *int64
	TargetRevision *string
	Error          *string
}

// Advance conditionally checkpoints a transfer workflow step.
func (r *TransferRepository) Advance(ctx context.Context, id string, phase model.TransferPhase, checkpoint TransferCheckpoint) error {
	store := r.Jobs()

	job, err := expectedJob(ctx, store, id)
	if err != nil {
		return err
	}

	if job.Type != model.JobTransfer || transferPhase(job) != phase {
		return ErrJobState
	}

	update := map[string]any{}

	if checkpoint.Archive != nil {
		update["total_bytes"], update["digest"] = checkpoint.Archive.Size, checkpoint.Archive.Digest
	}

	if checkpoint.Offset != nil {
		update["transferred_bytes"] = *checkpoint.Offset
	}

	if checkpoint.Error != nil {
		update["error"] = *checkpoint.Error
	}

	if checkpoint.TargetRevision != nil {
		data, err := job.TransferData()
		if err != nil {
			return err
		}

		data.TargetRevision = *checkpoint.TargetRevision

		encoded, err := json.Marshal(data)
		if err != nil {
			return err
		}

		update["data"] = string(encoded)
	}

	var next model.TransferPhase

	switch checkpoint.Phase {
	case model.TransferPhaseFailed:
		update["status"] = model.JobFailed
		next = checkpoint.ResumePhase
	case model.TransferPhaseCancelling:
		update["status"] = model.JobCancelling
	case model.TransferPhaseComplete:
		return store.Finish(ctx, job, false)
	case model.TransferPhaseCancelled:
		return store.Finish(ctx, job, true)
	default:
		next = checkpoint.Phase
	}

	if next != "" {
		step := transferStep(next)
		if step == "" {
			return ErrJobState
		}

		update["step"] = step
	}

	return store.Advance(ctx, job, update)
}

// Commit atomically changes placement after verified import.
func (r *TransferRepository) Commit(ctx context.Context, id string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		store := NewJobRepository(tx, r.publisher)

		job, err := expectedJob(ctx, store, id)
		if err != nil {
			return err
		}

		if job.Type != model.JobTransfer || job.Status != model.JobRunning || job.Step != model.JobCommitting {
			return ErrJobState
		}

		transfer, err := store.transferWork(ctx, job, true)
		if err != nil {
			return err
		}

		var target database.Spark
		if err := tx.Where("id = ? AND disabled = ?", job.TargetSparkID, false).Take(&target).Error; err != nil {
			return ErrServerPlacement
		}

		servers, err := reservedServers(tx, target.ID, job.SourceServerID)
		if err != nil {
			return err
		}

		if err := checkReservations(target, append(servers, transferRecord(job.SourceServerID, transfer.TargetConfiguration))); err != nil {
			return err
		}

		ports, err := json.Marshal(transfer.TargetConfiguration.Ports)
		if err != nil {
			return err
		}

		data, err := job.TransferData()
		if err != nil {
			return err
		}

		result := tx.Model(&database.Server{}).Where("id = ? AND spark_id = ?", job.SourceServerID, job.SourceSparkID).Updates(map[string]any{"spark_id": target.ID, "ports": string(ports), "retained_reservation": nil, "ember_hash": data.TargetRevision})
		if result.Error != nil {
			return result.Error
		}

		if result.RowsAffected != 1 {
			return ErrJobState
		}

		return store.Advance(ctx, job, map[string]any{"step": model.JobCleanup, "error": ""})
	})
}

// Retry requests a new attempt without releasing reservations.
func (r *TransferRepository) Retry(ctx context.Context, id string) error {
	return r.Jobs().Change(ctx, id, false)
}

// Cancel requests cleanup before placement commit begins.
func (r *TransferRepository) Cancel(ctx context.Context, id string) error {
	return r.Jobs().Change(ctx, id, true)
}
