//go:build !production

package devspark

import (
	"context"
	"log/slog"
	"strings"

	"campfire/internal/campfire/agents/rpc"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// HoldNextInstall stalls the next installer container, not the Spark state machine.
func (r *Runtime) HoldNextInstall(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.holdNext == nil {
		r.holdNext = make(map[string]bool)
	}

	r.holdNext[id] = true
}

func (r *Runtime) consumeHold(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	hold := r.holdNext[id]
	delete(r.holdNext, id)

	return hold
}

// Action executes a runtime request before notifying any development game publisher.
func (r *Runtime) Action(ctx context.Context, spark string, q model.RuntimeRequest) (model.RuntimeStatus, error) {
	n, ctx, done, err := r.connect(ctx, spark)
	if err != nil {
		return model.RuntimeStatus{}, err
	}
	defer done()

	response, err := n.command(ctx, protocol.Command{Name: protocol.ServerAction, Runtime: &q})

	status, err := rpc.Status(response, err, q.ServerID)
	if err != nil {
		return model.RuntimeStatus{}, err
	}

	if q.Action == model.ServerActionCommand && strings.TrimSpace(q.Content) == "mock-runtime outdated" {
		d, loadErr := n.store.Deployment(spark, q.ServerID)
		if loadErr != nil {
			return status, loadErr
		}

		err = n.manager.RefreshDevelopmentImage(ctx, d.Configuration.Image)
	}

	if q.Action == model.ServerActionCommand && strings.HasPrefix(q.Content, "mock-config ") {
		err = r.configurationCommand(ctx, spark, q.Content)
	}

	if q.Action == model.ServerActionMetrics && status.State == model.RuntimeStateRunning && !status.Busy && r.opts.OnRunningSample != nil {
		d, loadErr := n.store.Deployment(spark, q.ServerID)
		if loadErr != nil {
			return status, loadErr
		}

		if d.Configuration.GameIntegration {
			// Metrics reports the container state, not application readiness.
			current, loadErr := n.command(ctx, protocol.Command{Name: protocol.ServerAction, Runtime: &model.RuntimeRequest{ServerID: q.ServerID, Action: model.ServerActionStatus}})

			sample, loadErr := rpc.Status(current, loadErr, q.ServerID)
			if loadErr != nil {
				return status, loadErr
			}

			if sample.Ready {
				if publishErr := r.opts.OnRunningSample(ctx, spark, q.ServerID); publishErr != nil && ctx.Err() == nil {
					slog.Warn("Development game publication", "server", q.ServerID, "error", publishErr)
				}
			}
		}
	}

	return status, err
}

// PublishGame is the in-process upstream transport. It enforces local Spark
// placement before handing a frame to the panel's normal ingestion service.
func (r *Runtime) PublishGame(ctx context.Context, spark, server string, p model.GamePublication, receive func(context.Context, string, protocol.GameFrame) error) error {
	n, ctx, done, err := r.connect(ctx, spark)
	if err != nil {
		return err
	}
	defer done()

	return n.session.PublishGame(ctx, server, p, receive)
}
