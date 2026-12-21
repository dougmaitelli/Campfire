package plugins

import "campfire/internal/shared/model"

// AllowsServerActions reports whether the plugin can request any server operation.
func (m Manifest) AllowsServerActions() bool {
	return m.Allows(PermissionServerPower) || m.Allows(PermissionServerBackup)
}

// ServerActionPermission returns the required grant, or an empty string for
// operations that plugins cannot request.
func ServerActionPermission(action model.ServerAction) string {
	switch action {
	case model.ServerActionStart, model.ServerActionStop, model.ServerActionRestart, model.ServerActionKill:
		return PermissionServerPower
	case model.ServerActionBackup:
		return PermissionServerBackup
	default:
		return ""
	}
}

// ServerActionOutcome describes admission, not the eventual Spark result.
type ServerActionOutcome string

// Admission outcomes are recorded in plugin activity.
const (
	ActionAccepted ServerActionOutcome = "accepted"
	ActionCooldown ServerActionOutcome = "cooldown"
	ActionDenied   ServerActionOutcome = "denied"
)
