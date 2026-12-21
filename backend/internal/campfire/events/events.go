// Package events defines application facts independently of storage and delivery providers.
package events

import (
	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/locale"
	"campfire/internal/campfire/notification"
	"campfire/internal/shared/model"
)

// Shared types

// Event is a typed application publication. Handlers accept these value types;
// an unsupported publication fails its transaction rather than disappearing.
type Event interface{ applicationEvent() }

// Actor identifies the authenticated caller, including delegated API tokens.
type Actor struct {
	UserID, APITokenID int64
	Username           string
}

// Game integrations

// GameEventRecorded follows insertion of a retained game event.
type GameEventRecorded struct {
	ServerID string
	RecordID int64
	Event    model.GameEvent
}

func (GameEventRecorded) applicationEvent() {}

// GameMediaRecorded follows a completed upload for an existing game event.
type GameMediaRecorded struct {
	GameEventRecorded
	Media model.GameMedia
}

func (GameMediaRecorded) applicationEvent() {}

// Server lifecycle

// PowerStateChanged follows a fresh observed transition or a confirmed restart.
type PowerStateChanged struct {
	ServerID          string
	Previous, Current model.RuntimeState
	Restarted         bool
}

func (PowerStateChanged) applicationEvent() {}

// OperationFinished follows the guarded transition to a terminal operation state.
// Commands and runtime error details are deliberately absent.
type OperationFinished struct {
	ServerID, OperationID string
	PluginID              string
	UserID                int64
	Username              string
	Action                model.ServerAction
	State                 execution.State
	BackupMode            model.BackupMode
}

func (OperationFinished) applicationEvent() {}

// Monitoring and alerts

// ConsoleAlertDetected contains both the retained detection and its server name.
// Notification handlers must exclude the detection's private console evidence.
type ConsoleAlertDetected struct {
	ServerID, ServerName string
	Alert                model.DetectedLogAlert
}

func (ConsoleAlertDetected) applicationEvent() {}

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

func (MonitoringAlertChanged) applicationEvent() {}

// Infrastructure

// SparkPortsAllocated reports only ranges actually appended during server creation.
type SparkPortsAllocated struct {
	Actor
	SparkID, ServerID string
	Added             []model.PortAllocation
}

func (SparkPortsAllocated) applicationEvent() {}

// Background jobs

// JobStateChanged excludes checkpoints, payloads, digests and runtime errors.
type JobStateChanged struct {
	ID                             string
	Type                           model.JobType
	SourceServerID, TargetServerID string
	Previous, Current              model.JobStatus
	Attempt                        int64
}

func (JobStateChanged) applicationEvent() {}

// Plugins

// PluginSuspended reports a transition to the faulted state without exposing
// the failed invocation, its settings or the provider response.
type PluginSuspended struct {
	PluginID string
}

func (PluginSuspended) applicationEvent() {}

// PluginNotificationRequested is an inbox request, never a subscribable
// server event. The worker supplies the identities, not the guest.
type PluginNotificationRequested struct {
	PluginID, ServerID string
	Title, Body        string
}

func (PluginNotificationRequested) applicationEvent() {}

// Notifications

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

func (NotificationRequested) applicationEvent() {}

// API requests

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

func (RequestStarted) applicationEvent() {}

// RequestFinished updates the durable request outcome after its handler returns.
type RequestFinished struct{ RequestStarted }

func (RequestFinished) applicationEvent() {}
