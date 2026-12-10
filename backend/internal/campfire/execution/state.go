// Package execution defines states for scheduled and manually tracked panel operations.
package execution

// State tracks an execution attempt from dispatch through its terminal result.
type State string

// Execution states retain their persisted and JSON values.
const (
	Pending     State = "pending"
	Queued      State = "queued"
	Dispatching State = "dispatching"
	Running     State = "running"
	Succeeded   State = "succeeded"
	Failed      State = "failed"
	Interrupted State = "interrupted"
	Cancelled   State = "cancelled"
	Skipped     State = "skipped"
)
