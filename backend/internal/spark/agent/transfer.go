package agent

import (
	"context"
	"errors"
	"os"

	"campfire/internal/shared/model"
)

// Job applies an archive operation using the server's stored deployment.
func (s *ConfigurationStore) Job(ctx context.Context, id string, request model.JobRequest) (model.JobResult, error) {
	deployment, err := s.savedDeployment(id, request.ServerID)
	if errors.Is(err, errInvalidServerIdentity) {
		return model.JobResult{}, errors.New("invalid transfer placement")
	}

	if errors.Is(err, os.ErrNotExist) && request.Operation == model.JobOperationDiscard {
		return model.JobResult{ID: request.ID, ServerID: request.ServerID, State: model.JobStateAbsent}, nil
	}

	if errors.Is(err, os.ErrNotExist) && request.Operation == model.JobOperationRelease {
		return model.JobResult{ID: request.ID, ServerID: request.ServerID, State: model.JobStateReleased}, nil
	}

	if isDeploymentReadError(err) {
		return model.JobResult{}, errors.New("deliver server configuration before transferring")
	}

	if errors.Is(err, errDeploymentPlacement) {
		return model.JobResult{}, errors.New("transfer placement mismatch")
	}

	if err != nil {
		return model.JobResult{}, err
	}

	runtime, ok := s.Runtime.(interface {
		Job(context.Context, model.Deployment, model.JobRequest) (model.JobResult, error)
	})
	if !ok {
		return model.JobResult{}, errors.New("spark transfer runtime unavailable")
	}

	return runtime.Job(ctx, deployment, request)
}
