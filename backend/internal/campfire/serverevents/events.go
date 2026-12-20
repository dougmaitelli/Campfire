// Package serverevents translates application facts into server snapshots and
// matches subscriptions without depending on a particular delivery mechanism.
package serverevents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"campfire/internal/campfire/events"
	"campfire/internal/campfire/execution"
	"campfire/internal/shared/model"
)

// Event is a server snapshot for matching and delivery, not a guest API.
// Source IDs are namespaced so different producers cannot collide in a binding.
type Event struct {
	ID          string                `json:"id"`
	SourceKey   string                `json:"source_key,omitempty"`
	ServerID    string                `json:"server_id"`
	Category    Category              `json:"category"`
	Type        string                `json:"type"`
	Title       string                `json:"title"`
	Body        string                `json:"body,omitempty"`
	OccurredAt  int64                 `json:"occurred_at"`
	Data        map[string]any        `json:"data"`
	FieldLabels model.GameFieldLabels `json:"field_labels,omitempty"`
	Attachment  *EventAttachment      `json:"attachment,omitempty"`
}

// EventAttachment references retained bytes; notification payloads never copy
// media blobs or expose authenticated panel download URLs to providers.
type EventAttachment struct {
	GameEventID int64           `json:"game_event_id"`
	Media       model.GameMedia `json:"media"`
}

// Validate excludes unbounded or structured data from notification payloads.
func (e Event) Validate() error {
	if !events.ValidSourceKey(e.SourceKey) {
		return errors.New("invalid server source reference")
	}

	if !validID(e.ID) || !validID(e.ServerID) || !e.Category.Valid() || !model.ValidGameEventType(e.Type) || e.OccurredAt < -62135596800 || e.OccurredAt > 253402300799 || e.Title == "" || len(e.Title) > 1024 || len(e.Body) > 8192 || !utf8.ValidString(e.Title+e.Body) || len(e.Data) > 32 {
		return errors.New("invalid server event")
	}

	for key, value := range e.Data {
		if !model.ValidGameEventType(key) {
			return errors.New("invalid server event field")
		}

		if _, ok := ScalarText(value); !ok {
			return errors.New("invalid server event value")
		}
	}

	if e.Attachment != nil && (e.Category != GameEvents || e.Attachment.GameEventID < 1 || !e.Attachment.Media.Valid() || e.Attachment.Media.Size < 1) {
		return errors.New("invalid server event attachment")
	}

	return e.FieldLabels.Validate(e.Data)
}

// ScalarText matches Activity's field dropdown representation, including false
// and zero. Empty filter values mean field presence, not an empty-string match.
func ScalarText(value any) (string, bool) {
	if text, ok := value.(string); ok {
		return text, utf8.ValidString(text) && len(text) <= 8192
	}

	switch value.(type) {
	case bool, float64, int, int64:
		encoded, err := json.Marshal(value)
		return string(encoded), err == nil
	default:
		return "", false
	}
}

func validID(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 256
}

// Project selects the facts shared by server event consumers. Each consumer
// still decides which categories and fields it can deliver.
func Project(source events.Event, at time.Time) (Event, bool) {
	switch event := source.(type) {
	case events.GameEventRecorded:
		out := GameEvent(event.ServerID, event.Event)
		out.SourceKey = events.GameEventSourceKey(event.RecordID)

		return out, true
	case events.GameMediaRecorded:
		return GameMediaEvent(event.ServerID, event.Event, event.RecordID, event.Media), true
	case events.ConsoleAlertDetected:
		return ConsoleAlert(event.ServerID, event.Alert), true
	case events.OperationFinished:
		return OperationResult(event.ServerID, event.OperationID, event.Action, event.State, event.BackupMode, at)
	case events.PowerStateChanged:
		kind := "server." + string(event.Current)
		if event.Restarted {
			kind = "server.restarted"
		}

		return Event{
			ID: "power:" + strconv.FormatInt(at.Unix(), 10), ServerID: event.ServerID, Category: PowerEvents,
			Type: kind, Title: "Server state: " + string(event.Current), OccurredAt: at.Unix(),
			Data: map[string]any{"state": string(event.Current), "previous_state": string(event.Previous)},
		}, true
	default:
		return Event{}, false
	}
}

// GameEvent keeps mod identity and data without attaching media bytes or URLs.
func GameEvent(serverID string, event model.GameEvent) Event {
	id := sha256.Sum256([]byte(event.ID))

	data := event.Data
	if data == nil {
		data = map[string]any{}
	}

	return Event{ID: "game:" + hex.EncodeToString(id[:]), ServerID: serverID, Category: GameEvents, Type: event.Type, Title: event.Title, OccurredAt: event.OccurredAt.Unix(), Data: data, FieldLabels: event.FieldLabels}
}

// GameMediaEvent routes each completed upload with the original event's filter
// fields, including uploads arriving after the text notification was delivered.
func GameMediaEvent(serverID string, event model.GameEvent, storedEventID int64, media model.GameMedia) Event {
	result := GameEvent(serverID, event)
	digest := sha256.Sum256([]byte(event.ID + "\x00" + media.ID))
	result.ID = "game_media:" + hex.EncodeToString(digest[:])
	result.Attachment = &EventAttachment{GameEventID: storedEventID, Media: media}
	result.SourceKey = events.GameEventSourceKey(storedEventID)

	return result
}

// ConsoleAlert deliberately omits evidence, paths, and raw console output.
func ConsoleAlert(serverID string, alert model.DetectedLogAlert) Event {
	return Event{ID: "console_alert:" + alert.ID, SourceKey: "console_alert:" + alert.ID, ServerID: serverID, Category: ConsoleAlerts, Type: "console.alert", Title: alert.Title, Body: alert.Message, OccurredAt: alert.DetectedAt, Data: map[string]any{"severity": string(alert.Severity), "phase": string(alert.Phase)}}
}

// OperationResult never equates dispatch acceptance with successful completion.
// Unconfirmed and skipped operations retain their explicit result state.
func OperationResult(serverID, id string, action model.ServerAction, state execution.State, backupMode model.BackupMode, now time.Time) (Event, bool) {
	if !slices.Contains([]execution.State{execution.Succeeded, execution.Failed, execution.Interrupted, execution.Skipped}, state) {
		return Event{}, false
	}

	category := PowerEvents

	switch action {
	case model.ServerActionBackup, model.ServerActionRestore:
		category = BackupEvents
	case model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill, model.ServerActionInstall, model.ServerActionUpdate, model.ServerActionUpdateRuntime, model.ServerActionReinstall:
	default:
		return Event{}, false
	}

	data := map[string]any{"action": string(action), "state": string(state), "operation_id": id}
	if action == model.ServerActionBackup {
		data["backup_mode"] = string(backupMode.Normalized())
	}

	return Event{ID: "operation:" + id, SourceKey: "operation:" + id, ServerID: serverID, Category: category, Type: string(action) + "." + string(state), Title: "Server " + string(action) + " " + string(state), OccurredAt: now.Unix(), Data: data}, true
}
