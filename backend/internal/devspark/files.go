//go:build !production

package devspark

import (
	"context"

	"campfire/internal/campfire/agents/rpc"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// Files executes a file operation on the node and preserves typed file errors.
func (r *Runtime) Files(ctx context.Context, spark string, q model.FileRequest) (model.FileResult, error) {
	result, err := r.dispatch(ctx, spark, protocol.Command{Name: protocol.ServerFiles, Files: &q})
	return rpc.Files(result, err, q.ServerID)
}
