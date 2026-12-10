package agent

import (
	"errors"
	"os"
	"path/filepath"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

var (
	errInvalidServerIdentity = errors.New("invalid server identity")
	errDeploymentPlacement   = errors.New("configuration placement mismatch")
)

// savedDeployment leaves read errors intact: only a missing file permits operations
// such as reading retained backups without a deployment.
func (s *ConfigurationStore) savedDeployment(sparkID, serverID string) (model.Deployment, error) {
	if !utils.IsValidResourceID(sparkID) || !utils.IsValidResourceID(serverID) {
		return model.Deployment{}, errInvalidServerIdentity
	}

	data, err := os.ReadFile(filepath.Join(s.Directory, sparkID, serverID+".json"))
	if err != nil {
		return model.Deployment{}, err
	}

	return decodePlacedDeployment(data, sparkID, serverID)
}

func decodePlacedDeployment(data []byte, sparkID, serverID string) (model.Deployment, error) {
	deployment, err := model.DecodeStoredDeployment(data)
	if err != nil {
		return model.Deployment{}, err
	}

	if deployment.ServerID != serverID || deployment.Configuration.SparkID != sparkID {
		return model.Deployment{}, errDeploymentPlacement
	}

	return deployment, nil
}

func isDeploymentReadError(err error) bool {
	_, ok := errors.AsType[*os.PathError](err)
	return ok
}
