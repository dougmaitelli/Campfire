//go:build !production

package devspark

import (
	"encoding/json"

	"campfire/internal/shared/model"
)

// The former simulator stored full authoring snapshots before it switched to
// execution-only deployments. Resolve the selected command against the saved
// Ember, not the panel's potentially newer definition or server settings.
type storedDeployment model.Deployment

func (d *storedDeployment) UnmarshalJSON(data []byte) error {
	var shape struct {
		Ember struct {
			Schema *int `json:"schema"`
		} `json:"ember"`
	}
	if err := json.Unmarshal(data, &shape); err != nil {
		return err
	}

	if shape.Ember.Schema == nil {
		return json.Unmarshal(data, (*model.Deployment)(d))
	}

	var saved struct {
		ServerID      string                    `json:"server_id"`
		Configuration model.ServerConfiguration `json:"configuration"`
		Ember         model.Ember               `json:"ember"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}

	projected, err := model.NewDeployment(saved.ServerID, saved.Configuration, saved.Ember)
	if err != nil {
		return err
	}

	*d = storedDeployment(projected)

	return nil
}

// These are the on-disk schemas of the former SQLite simulator. Only the
// one-time importer and fixture bootstrap use them; materialization drops them.
type runtimeRecord struct {
	ServerID         string `gorm:"primaryKey"`
	SparkID          string
	Deployment       storedDeployment `gorm:"serializer:json"`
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
	Deployment storedDeployment `gorm:"serializer:json"`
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
	return runtimeRecord{ServerID: deployment.ServerID, SparkID: spark, Deployment: storedDeployment(deployment), State: model.RuntimeStateNotInstalled}
}
