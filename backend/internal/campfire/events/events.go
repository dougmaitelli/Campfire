// Package events defines application facts independently of storage and delivery providers.
package events

import (
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/notification"
	"campfire/internal/shared/model"
)

// Event is a typed application publication. Handlers accept these value types;
// an unsupported publication fails its transaction rather than disappearing.
type Event interface{ applicationEvent() }

// GameEventRecorded follows insertion of a retained game event.
type GameEventRecorded struct {
	ServerID string
	RecordID int64
	Event    model.GameEvent
}

// GameMediaRecorded follows a completed upload for an existing game event.
type GameMediaRecorded struct {
	GameEventRecorded
	Media model.GameMedia
}

// ConsoleAlertDetected contains both the retained detection and its server name.
// Notification handlers must exclude the detection's private console evidence.
type ConsoleAlertDetected struct {
	ServerID, ServerName string
	Alert                model.DetectedLogAlert
}

// Actor identifies the authenticated caller, including delegated API tokens.
type Actor struct {
	UserID, APITokenID int64
	Username           string
}

// SparkPortsAllocated reports only ranges actually appended during server creation.
type SparkPortsAllocated struct {
	Actor
	SparkID, ServerID string
	Added             []model.PortAllocation
}

// OperationFinished follows the guarded transition to a terminal operation state.
// Commands and runtime error details are deliberately absent.
type OperationFinished struct {
	ServerID, OperationID string
	UserID                int64
	Username              string
	Action                model.ServerAction
	State                 execution.State
	BackupMode            model.BackupMode
}

// MonitoringAlertChanged reports a sustained monitoring condition transition.
// Notification formatting, severity and routing belong to publication handlers.
type MonitoringAlertChanged struct {
	Message              *locale.Notification
	ID                   string
	TargetType           notification.Target
	TargetID, Name, Code string
	Body                 string
	Active               bool
}

// JobStateChanged excludes checkpoints, payloads, digests and runtime errors.
type JobStateChanged struct {
	ID                             string
	Type                           model.JobType
	SourceServerID, TargetServerID string
	Previous, Current              model.JobStatus
	Attempt                        int64
}

// RequestStarted and RequestFinished contain allowlisted request facts for the
// audit handler. They never include request bodies or raw transport responses.
type RequestStarted struct {
	ID         string
	UserID     *int64
	Username   string
	APITokenID int64
	Action     audit.Action
	Target     string
	Outcome    audit.Outcome
	Status     int
}

// RequestFinished updates the durable request outcome after its handler returns.
type RequestFinished struct{ RequestStarted }

// PowerStateChanged follows a fresh observed transition or a confirmed restart.
type PowerStateChanged struct {
	ServerID          string
	Previous, Current model.RuntimeState
	Restarted         bool
}

// NotificationRequested preserves the existing inbox/Apprise notification policy
// for account, server, and Spark notifications. It does not imply integration delivery.
type NotificationRequested struct {
	Message    *locale.Notification
	ID         int64
	SourceKey  string
	TargetType notification.Target
	TargetID   string
	Kind       notification.Kind
	Severity   notification.Severity
	Title      string
	Body       string
}

func (GameEventRecorded) applicationEvent()      {}
func (GameMediaRecorded) applicationEvent()      {}
func (ConsoleAlertDetected) applicationEvent()   {}
func (SparkPortsAllocated) applicationEvent()    {}
func (OperationFinished) applicationEvent()      {}
func (PowerStateChanged) applicationEvent()      {}
func (NotificationRequested) applicationEvent()  {}
func (MonitoringAlertChanged) applicationEvent() {}
func (JobStateChanged) applicationEvent()        {}
func (RequestStarted) applicationEvent()         {}
func (RequestFinished) applicationEvent()        {}
