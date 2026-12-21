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

// RunState records the durable execution phase. Sending covers both outbound
// requests and storage writes, since either can make replay unsafe.
type RunState string

// Only pending, running and sending runs occupy queue capacity.
const (
	RunPending   RunState = "pending"
	RunRunning   RunState = "running"
	RunSending   RunState = "sending"
	RunDelivered RunState = "delivered"
	RunFailed    RunState = "failed"
	RunCancelled RunState = "cancelled"
)

// RequestFailed marks failures where replay could repeat a write.
const RequestFailed = "plugin.request_failed"

// LeasedStates exclude concurrent executions of the same installation.
func LeasedStates() []RunState { return []RunState{RunRunning, RunSending} }

// ActiveStates can be claimed, recovered or revoked.
func ActiveStates() []RunState { return []RunState{RunPending, RunRunning, RunSending} }

// TerminalStates may be pruned from activity history.
func TerminalStates() []RunState { return []RunState{RunDelivered, RunFailed, RunCancelled} }
