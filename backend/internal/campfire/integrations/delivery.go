package integrations

import (
	"slices"
	"time"

	"campfire/internal/campfire/notification"
)

// Delivery phases are panel-local values in the existing message state column.
// Claimed work is safe to retry; a lost sending lease requires reconciliation.
const (
	// MessageReceipt retains only the event identity after history expires.
	MessageReceipt            notification.DeliveryState = "receipt"
	MessageClaimed            notification.DeliveryState = "claimed"
	MessageSending            notification.DeliveryState = "sending"
	MessageReconciling        notification.DeliveryState = "reconciling"
	MessageUncertain          notification.DeliveryState = "uncertain"
	MessageUnverified         notification.DeliveryState = "unverified"
	MessageRateLimited        notification.DeliveryState = "rate_limited"
	MessageGlobalLimited      notification.DeliveryState = "global_rate_limited"
	MessageLocalUncertain     notification.DeliveryState = "rate_limited_uncertain"
	MessageGlobalUncertain    notification.DeliveryState = "global_rate_limited_uncertain"
	MessageCredentialsBlocked notification.DeliveryState = "credentials_blocked"
	MessageDestinationBlocked notification.DeliveryState = "destination_blocked"
	DeliveryAttempts                                     = 8
	DeliveryLease                                        = 2 * time.Minute
	ExhaustedMessage                                     = "Delivery stopped after repeated unsuccessful attempts."
	UnverifiedMessage                                    = "Delivery could not be confirmed. The message will not be sent again."
)

// DeliveryFailure is safe to expose; provider adapters must not copy raw errors.
type DeliveryFailure struct {
	Message    string
	RetryAfter time.Duration
	Global     bool
	Permanent  bool
	Uncertain  bool
	Blocked    bool
}

func (e *DeliveryFailure) Error() string { return e.Message }

// DeliveryState hides worker phases while preserving actionable uncertainty.
func DeliveryState(state notification.DeliveryState) string {
	switch {
	case state == notification.DeliveryDelivered:
		return "delivered"
	case FailedMessage(state):
		return "failed"
	case slices.Contains(UncertainStates(), state):
		return "uncertain"
	default:
		return "pending"
	}
}

// FailedMessage includes operational pauses that need explicit intervention.
func FailedMessage(state notification.DeliveryState) bool {
	return slices.Contains(FailureStates(), state)
}

// FailureStates returns the persisted states represented as Failed in the UI.
func FailureStates() []notification.DeliveryState {
	return []notification.DeliveryState{notification.DeliveryFailed, MessageUnverified, MessageCredentialsBlocked, MessageDestinationBlocked}
}

// UncertainStates returns the persisted states represented as Unconfirmed in the UI.
func UncertainStates() []notification.DeliveryState {
	return []notification.DeliveryState{MessageUncertain, MessageLocalUncertain, MessageGlobalUncertain, MessageReconciling}
}
