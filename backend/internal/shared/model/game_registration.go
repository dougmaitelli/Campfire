package model

import (
	"errors"
	"strings"

	"campfire/internal/shared/limits"
)

// GameRegistration replaces publisher-owned display definitions for one server.
// Revision is monotonically increasing; an identical revision is safe to retry.
// No state values or event data are included in registration.
type GameRegistration struct {
	Revision        int64                      `json:"revision"`
	StateFields     GameFieldLabels            `json:"state_fields,omitempty"`
	SecondaryFields []string                   `json:"secondary_fields,omitempty"`
	EventFields     map[string]GameFieldLabels `json:"event_fields,omitempty"`
}

// Validate bounds definitions independently of any particular publication.
func (r GameRegistration) Validate() error {
	if r.Revision < 1 || r.Revision > 9007199254740991 || len(r.EventFields) > limits.GameFields {
		return errors.New("invalid game registration revision or event type count")
	}

	if err := r.StateFields.validateDefinitions(); err != nil {
		return err
	}

	// Use presentation IDs to distinguish built-ins from custom fields with the same name.
	if len(r.SecondaryFields) > limits.GameFields+2 {
		return errors.New("too many secondary game fields")
	}

	seen := make(map[string]bool, len(r.SecondaryFields))
	for _, id := range r.SecondaryFields {
		key, custom := strings.CutPrefix(id, "field.")
		if seen[id] || (id != "players" && id != "capacity" && (!custom || !validGameFieldName(key))) {
			return errors.New("invalid or duplicate secondary game field")
		}

		seen[id] = true
	}

	for eventType, labels := range r.EventFields {
		if !ValidGameEventType(eventType) {
			return errors.New("invalid registered game event type")
		}

		if err := labels.validateDefinitions(); err != nil {
			return err
		}
	}

	return nil
}
