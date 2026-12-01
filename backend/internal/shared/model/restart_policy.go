package model

// RestartPolicy controls Docker's automatic restarts for the game container only.
type RestartPolicy string

// Supported restart modes deliberately exclude Docker's always policy so a manual stop is respected.
const (
	RestartUnlessStopped RestartPolicy = "unless-stopped"
	RestartOnFailure     RestartPolicy = "on-failure"
	RestartNever         RestartPolicy = "no"
)

// Effective keeps older server definitions and Spark deployment snapshots compatible.
func (p RestartPolicy) Effective() RestartPolicy {
	if p == "" {
		return RestartUnlessStopped
	}

	return p
}

// Valid accepts only supported policies (or the legacy omitted default).
func (p RestartPolicy) Valid() bool {
	switch p.Effective() {
	case RestartUnlessStopped, RestartOnFailure, RestartNever:
		return true
	}

	return false
}
