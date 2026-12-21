// Package notification defines panel inbox, delivery, and alert values.
package notification

import (
	"errors"
	"net/http"
	"strconv"
	"time"
)

// Outcome is the dispatcher's decision for one completed provider attempt.
// Next includes per-item backoff. CooldownUntil is the provider's deadline
// alone and can still apply to other work after this item is exhausted.
type Outcome struct {
	State         DeliveryState
	Error         string
	At            time.Time
	Next          time.Time
	CooldownUntil time.Time
}

// PushAttempts also bounds recovery of abandoned browser push leases.
const PushAttempts = 8

// RetryAfter parses both HTTP forms. A delay larger than uint32 seconds
// saturates instead of wrapping into an immediate retry.
func RetryAfter(header string) time.Time {
	if header == "" {
		return time.Time{}
	}

	if seconds, err := strconv.ParseUint(header, 10, 32); err == nil || errors.Is(err, strconv.ErrRange) {
		return time.Now().Add(time.Duration(seconds) * time.Second)
	}

	stamp, _ := http.ParseTime(header)

	return stamp
}

// Target identifies the resource whose access controls an inbox entry.
type Target string

// Kind identifies why an inbox message was produced.
type Kind string

// Severity determines a message's presentation and delivery priority.
type Severity string

// DeliveryState tracks external delivery independently of inbox read state.
type DeliveryState string

// Notification and delivery values retain their persisted and JSON representation.
const (
	TargetAccount Target = "account"
	TargetServer  Target = "server"
	TargetSpark   Target = "spark"

	KindTest     Kind = "test"
	KindAlert    Kind = "alert"
	KindRecovery Kind = "recovery"
	KindBackup   Kind = "backup"
	KindHealth   Kind = "health"
	KindSchedule Kind = "schedule"

	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityFailure Severity = "failure"
	SeveritySuccess Severity = "success"

	DeliveryPending   DeliveryState = "pending"
	DeliveryDelivered DeliveryState = "delivered"
	DeliveryFailed    DeliveryState = "failed"
)

// AlertCondition distinguishes unavailable observations from healthy and unhealthy ones.
type AlertCondition int

// Conditions distinguish missing observations from successful measurements.
const (
	AlertUnknown   AlertCondition = -1
	AlertHealthy   AlertCondition = 0
	AlertUnhealthy AlertCondition = 1
)
