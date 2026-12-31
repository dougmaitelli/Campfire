package database

import (
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/execution"
	"campfire/internal/shared/model"
)

// ScheduleActionPlugin runs on the panel and is never a Spark runtime command.
const ScheduleActionPlugin model.ServerAction = "plugin"

// Schedule defines a scheduled action. History survives schedule deletion.
type Schedule struct {
	Revision            int64                `gorm:"not null;default:1" json:"revision"`
	InitialServerID     *string              `gorm:"type:text;uniqueIndex:uidx_schedules_initial_server_id" json:"-"`
	InitialBackup       bool                 `gorm:"-" json:"-"`
	BackupStopServer    bool                 `gorm:"not null;default:false" json:"backup_stop_server"`
	BackupMode          model.BackupMode     `gorm:"type:text;not null;default:'full'" json:"backup_mode"`
	AuthorizationScopes []model.PermissionID `gorm:"serializer:json;type:text" json:"-"`
	ID                  string               `gorm:"type:text;primaryKey" json:"id"`
	ServerID            string               `gorm:"type:text;not null;index" json:"server_id"`
	Server              Server               `gorm:"foreignKey:ServerID;constraint:OnDelete:CASCADE" json:"-"`
	Name                string               `gorm:"type:text;not null" json:"name"`
	Action              model.ServerAction   `gorm:"type:text;not null" json:"action"`
	PluginID            string               `gorm:"type:text;not null;default:''" json:"plugin_id,omitempty"`
	PluginAction        string               `gorm:"type:text;not null;default:''" json:"plugin_action,omitempty"`
	PluginDigest        string               `gorm:"type:text;not null;default:''" json:"plugin_digest,omitempty"`
	PluginManual        bool                 `gorm:"not null;default:false" json:"plugin_manual,omitempty"`
	PluginUnavailable   bool                 `gorm:"->;-:migration" json:"plugin_unavailable,omitempty"`
	Command             string               `gorm:"type:text;not null" json:"-"`
	CronExpression      string               `gorm:"type:text;not null;default:''" json:"cron_expression"`
	TimeZone            string               `gorm:"type:text;not null;default:'UTC'" json:"time_zone"`
	OnlyWhenRunning     bool                 `gorm:"not null;default:false" json:"only_when_running"`
	NextRunAt           int64                `gorm:"not null;index" json:"next_run_at"`
	Enabled             bool                 `gorm:"not null" json:"enabled"`
	RunAsUserID         int64                `gorm:"not null" json:"run_as_user_id"`
	Username            string               `gorm:"->;-:migration" json:"username"` // Current user lookup; not a stored schedule column.
	CreatedAt           int64                `gorm:"not null;autoCreateTime" json:"created_at"`
}

// ScheduleRun records manual and recurring operations without foreign-key cascades.
type ScheduleRun struct {
	Trigger                 execution.Trigger    `gorm:"-" json:"trigger,omitempty"`
	BackupStopServer        bool                 `gorm:"not null;default:false" json:"backup_stop_server"`
	BackupMode              model.BackupMode     `gorm:"type:text;not null;default:'full'" json:"backup_mode"`
	AuthorizationPermission model.PermissionID   `gorm:"type:text;not null;default:''" json:"-"`
	AuthorizationScopes     []model.PermissionID `gorm:"serializer:json;type:text" json:"-"`
	OnlyWhenRunning         bool                 `gorm:"not null;default:false" json:"-"`
	ID                      string               `gorm:"type:text;primaryKey" json:"id"`
	ScheduleID              string               `gorm:"type:text;not null;index:idx_schedule_runs_schedule_state,priority:1" json:"schedule_id"`
	Recurring               bool                 `gorm:"not null" json:"recurring"`
	RetryOf                 string               `gorm:"type:text;not null" json:"retry_of"`
	ServerID                string               `gorm:"type:text;not null;index" json:"server_id"`
	ServerName              string               `gorm:"type:text;not null" json:"server_name"`
	UserID                  int64                `gorm:"not null" json:"user_id"`
	Username                string               `gorm:"type:text;not null" json:"username"`
	Action                  model.ServerAction   `gorm:"type:text;not null" json:"action"`
	PluginID                string               `gorm:"type:text;not null;default:''" json:"plugin_id,omitempty"`
	PluginAction            string               `gorm:"type:text;not null;default:''" json:"plugin_action,omitempty"`
	PluginDigest            string               `gorm:"type:text;not null;default:''" json:"plugin_digest,omitempty"`
	PluginOperationToken    string               `gorm:"type:text;not null;default:''" json:"-"`
	Content                 string               `gorm:"type:text;not null" json:"-"`
	State                   execution.State      `gorm:"type:text;not null;index;index:idx_schedule_runs_schedule_state,priority:2" json:"state"`
	Message                 string               `gorm:"type:text;not null" json:"message"`
	CreatedAt               int64                `gorm:"not null;autoCreateTime:false;index" json:"created_at"`
	StartedAt               int64                `gorm:"not null" json:"started_at"`
	FinishedAt              int64                `gorm:"not null;index" json:"finished_at"`
	PolledAt                int64                `gorm:"not null;index" json:"-"`
}

// AuditEvent stores allowlisted metadata, never request or response bodies.
type AuditEvent struct {
	APITokenID  int64         `gorm:"not null;default:0" json:"api_token_id,omitempty"`
	ID          string        `gorm:"type:text;primaryKey" json:"id"`
	UserID      *int64        `gorm:"index" json:"user_id"`
	User        *User         `gorm:"foreignKey:UserID;constraint:OnDelete:RESTRICT" json:"user,omitempty"`
	Username    string        `gorm:"type:text;not null" json:"username"`
	Action      audit.Action  `gorm:"type:text;not null;index" json:"action"`
	Target      string        `gorm:"type:text;not null;index" json:"target"`
	PluginID    string        `gorm:"type:text;not null;default:''" json:"plugin_id,omitempty"`
	OperationID string        `gorm:"type:text;not null;default:''" json:"operation_id,omitempty"`
	Outcome     audit.Outcome `gorm:"type:text;not null" json:"outcome"`
	Status      int           `gorm:"not null" json:"status"`
	CreatedAt   int64         `gorm:"not null;autoCreateTime:false;index" json:"created_at"`
}
