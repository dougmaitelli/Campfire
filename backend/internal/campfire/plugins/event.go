package plugins

import (
	"encoding/json"

	"campfire/internal/campfire/serverevents"
)

var eventPermissions = map[serverevents.Category]string{
	serverevents.PowerEvents:   "events.power",
	serverevents.BackupEvents:  "events.backups",
	serverevents.ConsoleAlerts: "events.alerts",
	serverevents.GameEvents:    "events.game",
}

func isEventPermission(permission string) bool {
	for _, name := range eventPermissions {
		if permission == name {
			return true
		}
	}

	return false
}

// EventTrigger projects a committed event for one attempt. Keep the snapshot
// unchanged while the guest reads individual fields and the full JSON value.
type EventTrigger struct {
	Event   serverevents.Event
	encoded []byte
}

// ServerID identifies the grant required for this event.
func (t *EventTrigger) ServerID() string { return t.Event.ServerID }

// Matches applies the permission boundary before any optional event filters.
func (t *EventTrigger) Matches(m Manifest) bool {
	permission, ok := eventPermissions[t.Event.Category]
	if !ok || t.Event.Attachment != nil || !m.Allows(permission) {
		return false
	}

	return len(m.Subscriptions) == 0 || t.Event.MatchesAny(m.Subscriptions)
}

// ReadInput exposes the event snapshot and its public text fields.
func (t *EventTrigger) ReadInput(key string, out []byte) (int, bool) {
	e := &t.Event

	var value string

	switch key {
	case "event":
		if t.encoded == nil {
			// Only expose v1 fields. New server event metadata is private by default.
			data, err := json.Marshal(serverevents.Event{
				ID: e.ID, ServerID: e.ServerID, Category: e.Category, Type: e.Type,
				Title: e.Title, Body: e.Body, OccurredAt: e.OccurredAt,
				Data: e.Data, FieldLabels: e.FieldLabels,
			})
			if err != nil {
				return 0, false
			}

			t.encoded = data
		}

		if len(t.encoded) <= len(out) {
			copy(out, t.encoded)
		}

		return len(t.encoded), true
	case "event.id":
		value = e.ID
	case "event.type":
		value = e.Type
	case "event.title":
		value = e.Title
	case "event.body":
		value = e.Body
	case "event.server_id":
		value = e.ServerID
	case "event.category":
		value = string(e.Category)
	default:
		return 0, false
	}

	if len(value) <= len(out) {
		copy(out, value)
	}

	return len(value), true
}
