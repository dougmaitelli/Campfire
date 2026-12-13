//go:build !production

package devspark

import (
	"context"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func seedTransferHistory(ctx context.Context, tx *gorm.DB) error {
	server, err := repository.NewServerRepository(tx).Get(ctx, "creative")
	if err != nil {
		return err
	}

	otherSpark := "mock-america"
	if server.SparkID == otherSpark {
		otherSpark = "mock-europe"
	}

	current, other := server.ServerConfiguration, server.ServerConfiguration
	other.SparkID = otherSpark
	now := time.Now().UTC()

	for _, item := range []database.ServerJob{
		{
			ID: "mock-completed-transfer", Type: model.JobTransfer, SourceServerID: server.ID, TargetServerID: server.ID, Attempt: 1, Step: model.JobCleanup, Data: "{}", SourceSparkID: other.SparkID, TargetSparkID: current.SparkID,
			Status:           model.JobCompleted,
			TransferredBytes: 768 << 20, TotalBytes: 768 << 20,
			CreatedAt: now.Add(-48 * time.Hour).Unix(), UpdatedAt: now.Add(-48*time.Hour + 3*time.Minute).Unix(),
		},
		{
			ID: "mock-cancelled-transfer", Type: model.JobTransfer, SourceServerID: server.ID, TargetServerID: server.ID, Attempt: 1, Step: model.JobCleanup, Data: "{}", SourceSparkID: current.SparkID, TargetSparkID: other.SparkID,
			Status:           model.JobCancelled,
			TransferredBytes: 256 << 20, TotalBytes: 768 << 20,
			CreatedAt: now.Add(-24 * time.Hour).Unix(), UpdatedAt: now.Add(-24*time.Hour + time.Minute).Unix(),
		},
	} {
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
	}

	return nil
}
