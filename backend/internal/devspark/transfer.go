//go:build !production

package devspark

import (
	"context"

	"campfire/internal/campfire/agents/rpc"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// Job dispatches one transfer operation to the node that owns its checkpoint.
func (r *Runtime) Job(ctx context.Context, spark string, q model.JobRequest) (model.JobResult, error) {
	result, err := r.dispatch(ctx, spark, protocol.Command{Name: protocol.ServerJob, Job: &q})
	return rpc.Job(result, err, q.ID, q.ServerID)
}
