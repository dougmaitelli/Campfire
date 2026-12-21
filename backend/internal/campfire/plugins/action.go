package plugins

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"campfire/internal/campfire/recurrence"
)

// ActionMode identifies the authority required to start an action.
type ActionMode string

// Action modes are separate grants: a schedule need not allow manual invocation.
const (
	ActionSchedule ActionMode = "schedule"
	ActionManual   ActionMode = "manual"
	ActionWebhook  ActionMode = "webhook"
)

// Action declares a server-scoped operation. SuggestedCron never creates a schedule.
type Action struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Description   string       `json:"description,omitempty"`
	Triggers      []ActionMode `json:"triggers"`
	SuggestedCron string       `json:"suggested_cron,omitempty"`
}

var actionID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func (m Manifest) validActions() bool {
	if len(m.Actions) > 32 {
		return false
	}

	seen := make(map[string]bool, len(m.Actions))
	for _, a := range m.Actions {
		if seen[a.ID] || !actionID.MatchString(a.ID) || strings.TrimSpace(a.Name) == "" || !displayText(a.Name, 128) || !displayText(a.Description, 512) {
			return false
		}

		seen[a.ID] = true

		if len(a.Triggers) == 0 || len(a.Triggers) > 3 {
			return false
		}

		for i, mode := range a.Triggers {
			if (mode != ActionSchedule && mode != ActionManual && mode != ActionWebhook) || slices.Contains(a.Triggers[:i], mode) {
				return false
			}
		}

		if a.SuggestedCron != "" {
			if !slices.Contains(a.Triggers, ActionSchedule) || !displayText(a.SuggestedCron, 256) {
				return false
			}

			// Check for an actual occurrence without making package validity
			// depend on the installation date or the panel's local zone.
			schedule, err := recurrence.Parse(a.SuggestedCron, "UTC")
			if err != nil || schedule.Next(time.Unix(0, 0).UTC()).IsZero() {
				return false
			}
		}
	}

	return true
}

// AllowsAction checks an exact action and mode, independently of server grants.
func (m Manifest) AllowsAction(id string, mode ActionMode) bool {
	for _, a := range m.Actions {
		if a.ID == id {
			return slices.Contains(a.Triggers, mode)
		}
	}

	return false
}

// ActionTrigger is the persisted input to one logical action run across attempts.
type ActionTrigger struct {
	ActionID   string     `json:"action_id"`
	Server     string     `json:"server_id"`
	RunID      string     `json:"run_id"`
	ScheduleID string     `json:"schedule_id,omitempty"`
	Mode       ActionMode `json:"mode"`
	Webhook    *Webhook   `json:"webhook,omitempty"`
}

// ServerID identifies the grant required for this action.
func (t *ActionTrigger) ServerID() string { return t.Server }

func validTriggerID(id string) bool {
	return strings.TrimSpace(id) != "" && displayText(id, 256)
}

// Matches requires both grants for a manual Run now on a scheduled action.
func (t *ActionTrigger) Matches(m Manifest) bool {
	if !actionID.MatchString(t.ActionID) || !validTriggerID(t.Server) || !validTriggerID(t.RunID) || !m.AllowsAction(t.ActionID, t.Mode) {
		return false
	}

	if t.Mode == ActionWebhook {
		return t.ScheduleID == "" && t.Webhook != nil && t.Webhook.valid()
	}

	if t.Webhook != nil {
		return false
	}

	switch t.Mode {
	case ActionSchedule:
		return validTriggerID(t.ScheduleID)
	case ActionManual:
		return t.ScheduleID == "" || (validTriggerID(t.ScheduleID) && m.AllowsAction(t.ActionID, ActionSchedule))
	default:
		return false
	}
}

// ReadInput exposes action identifiers and only the authenticated webhook input.
func (t *ActionTrigger) ReadInput(key string, out []byte) (int, bool) {
	switch key {
	case "trigger.kind":
		return readInputText(string(t.Mode), out)
	case "action.id":
		return readInputText(t.ActionID, out)
	case "action.server_id":
		return readInputText(t.Server, out)
	case "action.run_id":
		return readInputText(t.RunID, out)
	case "action.schedule_id":
		if t.ScheduleID != "" {
			return readInputText(t.ScheduleID, out)
		}
	}

	if t.Mode == ActionWebhook && t.Webhook != nil {
		switch key {
		case "webhook.delivery_id":
			return readInputText(t.Webhook.DeliveryID, out)
		case "webhook.body":
			if len(t.Webhook.Body) <= len(out) {
				copy(out, t.Webhook.Body)
			}

			return len(t.Webhook.Body), true
		}
	}

	return 0, false
}
