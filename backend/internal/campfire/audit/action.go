// Package audit defines actions and outcomes recorded in the panel audit log.
package audit

// Action identifies a logical operation in the audit log.
type Action string

// ResourceAction builds a namespaced action without changing its stored value.
func ResourceAction(resource, action string) Action {
	return Action(resource + "." + action)
}

// Outcome describes the request, independently of any execution it started.
type Outcome string

// Request outcomes include accepted operations whose execution finishes separately.
const (
	Pending     Outcome = "pending"
	Accepted    Outcome = "accepted"
	Succeeded   Outcome = "succeeded"
	Failed      Outcome = "failed"
	Interrupted Outcome = "interrupted"
	Cancelled   Outcome = "cancelled"
	Skipped     Outcome = "skipped"
)
