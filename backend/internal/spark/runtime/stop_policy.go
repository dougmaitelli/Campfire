package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// The saved deployment may already describe a different restart policy. Only
// restore the actual policy of the same container, never a replacement by name.
func (m *Manager) withRestartDisabled(ctx context.Context, id string, stop func() error) error {
	host := m.containers()

	target, policy, err := host.RestartPolicy(ctx, container(id))
	if err != nil {
		return err
	}

	// A failed update can already have taken effect. Skip the stop in that
	// case, but reconcile the policy just as we would for a failed stop.
	actionErr := host.SetRestartPolicy(ctx, target, "no")
	if actionErr == nil {
		finish := m.expectCrashStop(ctx, id)
		defer finish()

		actionErr = stop()
	}

	if actionErr == nil || policy == "no" {
		return actionErr
	}

	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	state, err := host.ContainerStatus(cleanup, target)
	if err == nil {
		switch state {
		case "running", "paused", "restarting":
			err = host.SetRestartPolicy(cleanup, target, policy)
		}
	}

	if err != nil && !errors.Is(err, ErrContainerNotFound) {
		return errors.Join(actionErr, fmt.Errorf("could not verify or restore the container restart policy: %w", err))
	}

	return actionErr
}
