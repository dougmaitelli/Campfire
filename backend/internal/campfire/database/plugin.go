package database

import (
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"
)

// Plugin holds the configured scope and package metadata, never secret values.
// A generation identifies one immutable lifecycle/configuration revision.
type Plugin struct {
	ID                   string                    `gorm:"type:text;primaryKey"`
	Generation           string                    `gorm:"type:text;not null"`
	ApprovedBy           int64                     `gorm:"not null;default:0"`
	State                plugins.InstallationState `gorm:"type:text;not null"`
	Manifest             plugins.Manifest          `gorm:"serializer:json;type:text;not null"`
	Digest               string                    `gorm:"type:text;not null"`
	ModuleDigest         string                    `gorm:"type:text;not null"`
	PreviousManifest     plugins.Manifest          `gorm:"serializer:json;type:text;not null"`
	PreviousDigest       string                    `gorm:"type:text;not null"`
	PreviousModuleDigest string                    `gorm:"type:text;not null"`
	Settings             map[string]string         `gorm:"serializer:json;type:text;not null"`
	SecretRefs           map[string]string         `gorm:"serializer:json;type:text;not null" json:"-"`
	Grants               []PluginGrant             `gorm:"foreignKey:PluginID;constraint:OnDelete:CASCADE"`
	Failures             int                       `gorm:"not null"`
	Error                string                    `gorm:"type:text;not null"`
	UpdatedAt            int64                     `gorm:"not null;autoUpdateTime:false"`

	// Discovery is independent of the installed package's lifecycle revision.
	UpdateCheckedAt int64  `gorm:"not null;default:0"`
	UpdateAvailable bool   `gorm:"not null;default:false"`
	UpdateVersion   string `gorm:"type:text;not null;default:''"`
	UpdateDigest    string `gorm:"type:text;not null;default:''"`
	UpdateError     string `gorm:"type:text;not null;default:''"`
	UpdateAutomatic bool   `gorm:"not null;default:false"`
}

// PluginSecretCleanup survives removal of the installation. A new file is
// pending until its reference commits; retired files become pending at commit.
type PluginSecretCleanup struct {
	Ref string `gorm:"type:text;primaryKey"`
}

// PluginGrant stores the configured scope, effective only when enabled. Its
// token fences retries if a server is deleted and its identifier later reused.
type PluginGrant struct {
	PluginID string `gorm:"type:text;primaryKey"`
	Plugin   Plugin `gorm:"foreignKey:PluginID;constraint:OnDelete:CASCADE"`
	ServerID string `gorm:"type:text;primaryKey;index"`
	Token    string `gorm:"type:text;not null"`
	Position int    `gorm:"not null"`
	Server   Server `gorm:"foreignKey:ServerID;constraint:OnDelete:CASCADE"`
	// Unlike a retryable plugin run, an accepted server operation must not
	// survive disabling and reapproving the same package and server.
	OperationToken string `gorm:"type:text;not null;default:''"`
}

// PluginManualReceipt keeps the rolling caller budget independent of activity
// pruning. It stores no action data and expires after the admission window.
type PluginManualReceipt struct {
	RunID      string `gorm:"type:text;primaryKey"`
	PluginID   string `gorm:"type:text;not null;index:idx_plugin_manual_receipts_rate,priority:1"`
	UserID     int64  `gorm:"not null;index:idx_plugin_manual_receipts_rate,priority:2"`
	AcceptedAt int64  `gorm:"not null;index;index:idx_plugin_manual_receipts_rate,priority:3"`
}

// PluginRun doubles as the outbox and bounded activity history. NextAttemptAt
// is a due time for pending work and a lease deadline while running or sending.
type PluginRun struct {
	ID       int64  `gorm:"primaryKey;autoIncrement;index:idx_plugin_runs_history,priority:2"`
	PluginID string `gorm:"type:text;not null;uniqueIndex:uidx_plugin_runs_event,priority:1;index:idx_plugin_runs_history,priority:1;index:idx_plugin_runs_queue,priority:1"`
	Plugin   Plugin `gorm:"foreignKey:PluginID;constraint:OnDelete:CASCADE"`
	// Generation records the revision that queued this run, not a live grant.
	Generation string `gorm:"type:text;not null"`
	Digest     string `gorm:"type:text;not null"`
	ServerID   string `gorm:"type:text;not null;uniqueIndex:uidx_plugin_runs_event,priority:2"`
	GrantToken string `gorm:"type:text;not null"`
	// Direct actions retain the caller. Scheduled actions retain the admin
	// and execution link. Events and webhooks have no initiating user.
	ActionUserID  int64  `gorm:"not null;default:0"`
	Delegated     bool   `gorm:"not null;default:false"`
	ScheduleRunID string `gorm:"type:text;not null;default:''"`
	EventID       string `gorm:"type:text;not null;uniqueIndex:uidx_plugin_runs_event,priority:3"`
	Type          string `gorm:"type:text;not null"`
	Payload       []byte
	State         plugins.RunState `gorm:"type:text;not null;index:idx_plugin_runs_queue,priority:2;index:idx_plugin_runs_due,priority:1"`
	Attempts      int              `gorm:"not null"`
	// Revision identifies an attempt for operator actions without exposing its worker lease.
	Revision      string `gorm:"type:text;not null"`
	Lease         string `gorm:"type:text;not null"`
	NextAttemptAt int64  `gorm:"not null;index:idx_plugin_runs_due,priority:2"`
	Error         string `gorm:"type:text;not null"`
	CreatedAt     int64  `gorm:"not null;autoCreateTime:false"`
	UpdatedAt     int64  `gorm:"not null;autoUpdateTime:false"`

	NoticeOutcome       plugins.NoticeOutcome       `gorm:"type:text;not null;default:''"`
	ServerAction        model.ServerAction          `gorm:"type:text;not null;default:''"`
	ServerActionOutcome plugins.ServerActionOutcome `gorm:"type:text;not null;default:''"`
	OperationID         string                      `gorm:"type:text;not null;default:''"`
}

// PluginValue is scoped by installation. The covering index lets quota checks
// sum stored bytes without reading any value blobs.
type PluginValue struct {
	PluginID string `gorm:"type:text;primaryKey;index:idx_plugin_values_storage,priority:1"`
	Plugin   Plugin `gorm:"foreignKey:PluginID;constraint:OnDelete:CASCADE"`
	Key      string `gorm:"type:text;primaryKey;index:idx_plugin_values_storage,priority:2"`
	Size     int    `gorm:"not null;index:idx_plugin_values_storage,priority:3"`
	Value    []byte `gorm:"not null"`
}
