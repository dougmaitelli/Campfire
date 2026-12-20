package plugins

// InstallationState controls whether an installation may receive events.
type InstallationState string

// Only an enabled installation has effective server grants.
const (
	Installed InstallationState = "installed"
	Enabled   InstallationState = "enabled"
	Disabled  InstallationState = "disabled"
	Faulted   InstallationState = "faulted"
)

// RunState records the durable delivery phase, including the send boundary.
type RunState string

// Once sending begins, an interrupted attempt is uncertain, not retryable.
const (
	RunPending   RunState = "pending"
	RunRunning   RunState = "running"
	RunSending   RunState = "sending"
	RunUncertain RunState = "uncertain"
	RunDelivered RunState = "delivered"
	RunFailed    RunState = "failed"
	RunCancelled RunState = "cancelled"
)

// LeasedStates exclude concurrent executions of the same installation.
func LeasedStates() []RunState { return []RunState{RunRunning, RunSending} }

// ActiveStates can be claimed, recovered or revoked without operator input.
func ActiveStates() []RunState { return []RunState{RunPending, RunRunning, RunSending} }

// OutstandingStates also reserve capacity for sends awaiting reconciliation.
func OutstandingStates() []RunState {
	return []RunState{RunPending, RunRunning, RunSending, RunUncertain}
}

// TerminalStates may be pruned from activity history.
func TerminalStates() []RunState { return []RunState{RunDelivered, RunFailed, RunCancelled} }
