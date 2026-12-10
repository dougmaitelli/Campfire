// Package notification defines panel inbox, delivery, and alert values.
package notification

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
