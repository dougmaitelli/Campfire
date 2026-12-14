package runtime

import (
	"errors"
	"strings"
)

// ContainerHost supplies container operations, observations, and inventory. Spark
// owns lifecycle decisions; only the Docker adapter knows its command syntax.
type ContainerHost interface {
	LifecycleHost
	ObservationHost
	InventoryHost
}

// ErrContainerNotFound distinguishes an absent container from an unreachable host.
var ErrContainerNotFound = errors.New("container not found")

type dockerHost struct{ Executor }

func classifyContainerError(output string, err error) error {
	if err != nil {
		message := strings.ToLower(output)
		if strings.Contains(message, "no such container") || strings.Contains(message, "no such object") {
			return errors.Join(err, ErrContainerNotFound)
		}
	}

	return err
}

func (m *Manager) containers() ContainerHost {
	if m.containerHost != nil {
		return m.containerHost
	}

	return dockerHost{m.Docker}
}

// Streams, telemetry, and stdin are optional host capabilities. Probe the
// underlying provider rather than advertising capabilities its transport lacks.
func (m *Manager) hostProvider() any {
	if m.containerHost != nil {
		return m.containerHost
	}

	return m.Docker
}
