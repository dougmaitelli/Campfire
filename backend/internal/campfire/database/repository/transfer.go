package repository

import (
	"context"
	"encoding/json"
	"fmt"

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

func reservedServers(tx *gorm.DB, sparkID, excludeID string) ([]database.Server, error) {
	return reservationRows(tx, sparkID, excludeID, 0, true)
}

// A provisioning grant exposes free ports, not the servers holding them. Include
// both sides of unfinished transfers even when the caller cannot view the server.
func provisioningReservations(tx, eligible *gorm.DB) ([]database.Server, error) {
	nodes := eligible.Select("1").Where("sparks.id IN (servers.spark_id, moving.source_spark_id, moving.target_spark_id)")
	return reservedServers(tx.Where("EXISTS (?)", nodes), "", "")
}

// Project both sides of a transfer from one database snapshot. The server row
// supplies the current placement; the job supplies only the opposite hold.
func reservationRows(tx *gorm.DB, sparkID, excludeID string, userID int64, admin bool) ([]database.Server, error) {
	jobs := unfinishedJobs(tx.Session(&gorm.Session{NewDB: true})).Select("source_server_id, source_spark_id, target_spark_id, data").Where("type = ?", model.JobTransfer)
	query := tx.Table("servers").Joins("LEFT JOIN (?) AS moving ON moving.source_server_id = servers.id", jobs).
		Select("servers.id, servers.spark_id, servers.cpu_limit, servers.memory_mb, servers.disk_mb, servers.ports, servers.retained_reservation, moving.source_spark_id AS source_node, moving.target_spark_id AS target_node, moving.data AS transfer_data")
	if sparkID != "" {
		query = query.Where("(servers.spark_id = ? OR moving.source_spark_id = ? OR moving.target_spark_id = ?)", sparkID, sparkID, sparkID)
	}
	if excludeID != "" {
		query = query.Where("servers.id <> ?", excludeID)
	}
	var rows []struct {
		database.Server        `gorm:"embedded"`
		SourceNode, TargetNode string
		TransferData           *string
	}
	if err := authorizedServers(query, userID, admin).Scan(&rows).Error; err != nil {
		return nil, err
	}
	servers := make([]database.Server, 0, len(rows))
	for _, row := range rows {
		if sparkID == "" || sparkID == row.SparkID {
			servers = append(servers, row.Server)
		}
		if row.TransferData == nil {
			continue
		}
		other := row.TargetNode
		if row.SparkID == row.TargetNode {
			other = row.SourceNode
		}
		if sparkID != "" && sparkID != other {
			continue
		}
		job := database.ServerJob{Type: model.JobTransfer, Data: *row.TransferData}
		data, err := job.TransferData()
		if err != nil {
			return nil, err
		}
		hold := row.Server
		hold.SparkID = other
		hold.RetainedReservation = nil
		hold.Ports = data.TargetPorts
		if other == row.SourceNode {
			hold.Ports = data.SourcePorts
			hold.DiskMB = max(hold.DiskMB, data.SourceDiskMB)
		}
		servers = append(servers, hold)
	}
	return servers, nil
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
func (r *TransferRepository) Create(ctx context.Context, transfer model.TransferWork, expectedEmberHash string) error {
	return database.Transaction(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := activeTransfer(tx, transfer.ServerID); err != nil {
			return err
		}

		server, err := NewServerRepository(tx).Get(ctx, transfer.ServerID)
		if err != nil {
			return err
		}

		if server.EmberHash != expectedEmberHash || server.EmberReviewRequired || !model.SameRuntimeConfiguration(server.ServerConfiguration, transfer.SourceConfiguration) {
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

// Get resolves transfer work from the protected server and placement data.
func (r *TransferRepository) Get(ctx context.Context, id string) (model.TransferWork, error) {
	store := r.Jobs()

	job, err := store.Get(ctx, id)
	if err != nil {
		return model.TransferWork{}, err
	}

	if job.Type != model.JobTransfer {
		return model.TransferWork{}, ErrAccessNotFound
	}

	return store.transferWork(ctx, job)
}

// Advance conditionally checkpoints a transfer workflow step.
func (r *TransferRepository) Advance(ctx context.Context, id string, phase model.TransferPhase, changes map[string]any) error {
	store := r.Jobs()

	job, err := expectedJob(ctx, store, id)
	if err != nil {
		return err
	}

	if job.Type != model.JobTransfer || transferPhase(job) != phase {
		return ErrJobState
	}

	update := map[string]any{}

	for _, field := range []string{"error", "transferred_bytes", "total_bytes", "digest"} {
		if value, ok := changes[field]; ok {
			update[field] = value
		}
	}

	if value, ok := changes["phase"]; ok {
		next := model.TransferPhase(fmt.Sprint(value))
		switch next {
		case model.TransferPhaseFailed:
			update["status"] = model.JobFailed
			if resume, ok := changes["resume_phase"]; ok {
				update["step"] = transferStep(model.TransferPhase(fmt.Sprint(resume)))
			}
		case model.TransferPhaseCancelling:
			update["status"] = model.JobCancelling
		case model.TransferPhaseComplete:
			return store.Finish(ctx, job, false)
		case model.TransferPhaseCancelled:
			return store.Finish(ctx, job, true)
		default:
			update["step"] = transferStep(next)
		}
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

		transfer, err := store.transferWork(ctx, job)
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

		result := tx.Model(&database.Server{}).Where("id = ? AND spark_id = ?", job.SourceServerID, job.SourceSparkID).Updates(map[string]any{"spark_id": target.ID, "ports": string(ports), "retained_reservation": nil})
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
