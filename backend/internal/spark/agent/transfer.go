package agent

import (
	"context"
	"errors"

	"campfire/internal/shared/model"
)

type jobRuntime interface {
	Job(context.Context, model.Deployment, model.JobRequest) (model.JobResult, error)
}

// Job applies an archive operation using the server's stored deployment.
func (s *ConfigurationStore) Job(ctx context.Context, id string, request model.JobRequest) (model.JobResult, error) {
	deployment, err := s.savedDeployment(id, request.ServerID)
	if errors.Is(err, errInvalidServerIdentity) {
		return model.JobResult{}, errors.New("invalid transfer placement")
	}

	if errors.Is(err, errDeploymentMissing) {
		switch request.Operation {
		case model.JobOperationDiscard:
			return model.JobResult{ID: request.ID, ServerID: request.ServerID, State: model.JobStateAbsent}, nil
		case model.JobOperationRelease:
			return model.JobResult{ID: request.ID, ServerID: request.ServerID, State: model.JobStateReleased}, nil
		}

		return model.JobResult{}, errors.New("deliver server configuration before transferring")
	}

	if errors.Is(err, errDeploymentPlacement) {
		return model.JobResult{}, errors.New("transfer placement mismatch")
	}

	if err != nil {
		return model.JobResult{}, err
	}

	runtime, ok := s.Runtime.(jobRuntime)
	if !ok {
		return model.JobResult{}, errors.New("spark transfer runtime unavailable")
	}

	return runtime.Job(ctx, deployment, request)
}
