//go:build !production

package devspark

import (
	"campfire/internal/shared/model"
)

// These are the on-disk schemas of the former SQLite simulator. Only the
// one-time importer and fixture bootstrap use them; materialization drops them.
type runtimeRecord struct {
	ServerID         string `gorm:"primaryKey"`
	SparkID          string
	Deployment       model.Deployment `gorm:"serializer:json"`
	SteamBuild       uint64           `gorm:"not null;default:0"`
	AppliedDiskMB    *int64
	ActiveResources  *model.RunningResources `gorm:"serializer:json"`
	ActiveRevision   string                  `gorm:"not null;default:''"`
	State            model.RuntimeState
	StartedAt        int64 `gorm:"not null;default:0"`
	StoppedAt        int64 `gorm:"not null;default:0"`
	OperationID      string
	Operation        model.ServerAction
	TransitionAt     int64 `gorm:"not null;default:0"`
	OperationState   model.OperationState
	Progress         string
	Failure          string
	ErrorCode        model.RuntimeErrorCode
	UpdateIncomplete bool
	ContainerAbsent  bool
	ConsolePhase     model.LogPhase
	LogCursor        int
	Logs             string
	LogObservation   *model.LogObservation `gorm:"serializer:json"`
	Files            fileTree              `gorm:"serializer:json"`
	FileModes        map[string]uint32     `gorm:"serializer:json"`
}

type transferDeployment struct {
	ServerID   string           `gorm:"primaryKey"`
	SparkID    string           `gorm:"primaryKey"`
	Deployment model.Deployment `gorm:"serializer:json"`
}

type transferRecord struct {
	ID            string `gorm:"primaryKey"`
	SparkID       string `gorm:"primaryKey;index:idx_mock_transfer_placement"`
	ServerID      string `gorm:"index:idx_mock_transfer_placement"`
	State         model.JobState
	Data          []byte
	Size          int64
	Digest        string
	ArchiveFormat string
	ArchiveName   string
	Attempt       int64
	Error         string
}

func (transferRecord) TableName() string { return "mock_transfers" }

type transferPayload struct {
	ID      string `json:",omitempty"`
	Runtime runtimeRecord
	Backups []backupRecord
}

func newRecord(spark string, deployment model.Deployment) runtimeRecord {
	return runtimeRecord{ServerID: deployment.ServerID, SparkID: spark, Deployment: deployment, State: model.RuntimeStateNotInstalled}
}
