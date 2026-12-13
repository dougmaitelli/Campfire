package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"campfire/internal/shared/model"
)

// ContainerEvent reports a container lifecycle observation. For a die event,
// ExitCode is -1 if the host did not report a valid code.
type ContainerEvent struct {
	Action, ContainerID, ServerID, Name string
	TimeNano                            int64
	Signal                              string
	ExitCode                            int
}

type dockerEvent struct {
	Action   string `json:"Action"`
	TimeNano int64  `json:"timeNano"`
	Actor    struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
}

type crashEventProvider interface {
	FollowCrashEvents(context.Context, func(ContainerEvent) error) error
}

var _ crashEventProvider = Docker{}

// FollowCrashEvents streams lifecycle evidence for managed containers.
func (Docker) FollowCrashEvents(ctx context.Context, emit func(ContainerEvent) error) error {
	// Docker retains only a bounded event history. Reconnects replay what Docker
	// still has; per-server durable cursors suppress duplicates. This is not a
	// guarantee to recover every exit while Docker or Spark was unavailable.
	command, err := dockerCommand(ctx, "events", "--since", time.Now().Add(-model.CrashRetention).UTC().Format(time.RFC3339), "--filter", "type=container", "--filter", "label=campfire.server", "--filter", "event=start", "--filter", "event=die", "--filter", "event=oom", "--filter", "event=kill", "--format", "{{json .}}")
	if err != nil {
		return err
	}

	pending := ""

	return followCommand(ctx, command, func(chunk string) error {
		pending += chunk
		for {
			line, rest, found := strings.Cut(pending, "\n")
			if !found {
				break
			}

			if len(line) > 64<<10 {
				return errors.New("oversized Docker event")
			}

			pending = rest

			var event dockerEvent
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				return errors.New("invalid Docker event")
			}

			if err := emit(event.observation()); err != nil {
				return err
			}
		}

		if len(pending) > 64<<10 {
			return errors.New("oversized Docker event")
		}

		return nil
	})
}

func (d dockerEvent) observation() ContainerEvent {
	attr := d.Actor.Attributes

	code, err := strconv.Atoi(attr["exitCode"])
	if err != nil || code < 0 || code > 255 {
		code = -1
	}

	return ContainerEvent{Action: d.Action, ContainerID: d.Actor.ID, TimeNano: d.TimeNano,
		ServerID: attr["campfire.server"], Name: attr["name"], Signal: attr["signal"], ExitCode: code}
}
