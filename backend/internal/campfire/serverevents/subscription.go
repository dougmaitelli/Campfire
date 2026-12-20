package serverevents

import (
	"errors"
	"strings"

	"campfire/internal/shared/utils"
)

// Category identifies a Campfire event source, independently of its destination.
type Category string

// Categories initially cover the existing server event sources.
const (
	GameEvents    Category = "game"
	PowerEvents   Category = "power"
	ConsoleAlerts Category = "console_alert"
	BackupEvents  Category = "backup"
)

// EventRule scopes field conditions to one event type; an empty type matches all.
type EventRule struct {
	Type   string            `json:"type"`
	Fields map[string]string `json:"fields,omitempty"`
}

// Subscription ORs event rules within one category. No rules includes all events.
type Subscription struct {
	Category Category    `json:"category"`
	Rules    []EventRule `json:"rules,omitempty"`
}

// ValidateSubscriptions checks category uniqueness and bounds event filters.
func ValidateSubscriptions(subscriptions []Subscription) error {
	seen := make(map[Category]bool, len(subscriptions))
	for _, subscription := range subscriptions {
		if !subscription.Category.Valid() || seen[subscription.Category] || len(subscription.Rules) > 128 {
			return errors.New("invalid subscriptions")
		}

		seen[subscription.Category] = true
		for _, rule := range subscription.Rules {
			if rule.Type != "" && (!utils.IsValidIdentifier(rule.Type) || len(rule.Type) > 128) || len(rule.Fields) > 32 {
				return errors.New("invalid event rule")
			}

			for field, value := range rule.Fields {
				if !utils.IsValidIdentifier(field) || len(field) > 64 || len(value) > 1024 || strings.ContainsRune(value, 0) {
					return errors.New("invalid subscription fields")
				}
			}
		}
	}

	return nil
}

// Valid accepts the event categories currently understood by Campfire.
func (c Category) Valid() bool {
	return c == GameEvents || c == PowerEvents || c == ConsoleAlerts || c == BackupEvents
}

// MatchesAny reports whether a subscriber explicitly selected this event.
func (e Event) MatchesAny(subscriptions []Subscription) bool {
	for _, subscription := range subscriptions {
		if subscription.Matches(e) {
			return true
		}
	}

	return false
}

// Matches ORs rule groups; each group ANDs its type and field conditions.
func (s Subscription) Matches(e Event) bool {
	if s.Category != e.Category {
		return false
	}

	if len(s.Rules) == 0 {
		return true
	}

	for _, rule := range s.Rules {
		if (rule.Type == "" || rule.Type == e.Type) && rule.matchesFields(e.Data) {
			return true
		}
	}

	return false
}

func (r EventRule) matchesFields(data map[string]any) bool {
	for field, expected := range r.Fields {
		value, exists := data[field]

		actual, scalar := ScalarText(value)
		if !exists || !scalar || expected != "" && !strings.EqualFold(actual, expected) {
			return false
		}
	}

	return true
}
