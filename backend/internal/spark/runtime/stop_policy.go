package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const inspectStopPolicy = `{{.Id}} {{.HostConfig.RestartPolicy.Name}}{{if .HostConfig.RestartPolicy.MaximumRetryCount}}:{{.HostConfig.RestartPolicy.MaximumRetryCount}}{{end}}`

// The saved deployment may already describe a different restart policy. Only
// restore the actual policy of the same container, never a replacement by name.
func (m *Manager) withRestartDisabled(ctx context.Context, id string, stop func() error) error {
	out, err := m.Docker.Run(ctx, nil, "inspect", "--format", inspectStopPolicy, container(id))
	if err != nil {
		return err
	}

	fields := strings.Fields(out)
	if len(fields) != 2 {
		return errors.New("could not determine the active container restart policy")
	}

	target, policy := fields[0], fields[1]
	if _, err = m.Docker.Run(ctx, nil, "update", "--restart", "no", target); err != nil {
		return err
	}

	finish := m.expectCrashStop(ctx, id)
	defer finish()

	stopErr := stop()
	if stopErr == nil || policy == "no" {
		return stopErr
	}

	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	state, err := m.Docker.Run(cleanup, nil, "inspect", "--format", "{{.State.Status}}", target)
	if err == nil {
		switch strings.TrimSpace(state) {
		case "running", "paused", "restarting":
			_, err = m.Docker.Run(cleanup, nil, "update", "--restart", policy, target)
		}
	}

	if err != nil {
		return errors.Join(stopErr, fmt.Errorf("could not verify or restore the container restart policy: %w", err))
	}

	return stopErr
}
