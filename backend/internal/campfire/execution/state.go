// Package execution defines states for scheduled and manually tracked panel operations.
package execution

// Trigger distinguishes an explicit request from an automatic occurrence.
type Trigger string

// Execution triggers identify how a run started in history and API responses.
const (
	Manual    Trigger = "manual"
	Scheduled Trigger = "schedule"
	Plugin    Trigger = "plugin"
)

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
