//go:build !production

package runtime

import (
	"context"
	"errors"
)

// Development uses NewWithHost, which never requests a local Docker daemon
// or kernel quotas. A standalone agent must not pass its preflight here.
func (m *Manager) initLocalHost(context.Context) {
	m.quotaUnavailable = "native game-data quota enforcement requires Linux"
	m.probeNamespace = func(context.Context) error { return errors.New("standalone Spark requires Linux") }
}
