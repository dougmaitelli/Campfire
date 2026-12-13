//go:build !production

package devspark

import (
	"context"
	"errors"

	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// Files executes a file operation on the node and preserves typed file errors.
func (r *Runtime) Files(ctx context.Context, spark string, q model.FileRequest) (model.FileResult, error) {
	result, err := r.dispatch(ctx, spark, protocol.Command{Name: protocol.ServerFiles, Files: &q})
	if err != nil {
		var failure *protocol.CommandError
		if errors.As(err, &failure) {
			return model.FileResult{}, &model.FileError{Code: model.FileErrorCode(failure.Code), Message: failure.Message}
		}

		return model.FileResult{}, err
	}

	return *result.Files, nil
}
