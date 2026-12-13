//go:build !production

package devspark

import (
	"context"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// Job dispatches one transfer operation to the node that owns its checkpoint.
func (r *Runtime) Job(ctx context.Context, spark string, q model.JobRequest) (model.JobResult, error) {
	result, err := r.dispatch(ctx, spark, protocol.Command{Name: protocol.ServerJob, Job: &q})
	if err != nil {
		return model.JobResult{}, err
	}

	return *result.Job, nil
}
