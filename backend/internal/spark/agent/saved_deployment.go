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
	errDeploymentMissing     = errors.New("deliver server configuration first")
	errDeploymentUnreadable  = errors.New("cannot read saved server configuration")
)

// Only a missing configuration permits absence fallbacks. Never send host paths to the panel.
func (s *ConfigurationStore) savedDeployment(sparkID, serverID string) (model.Deployment, error) {
	if !utils.IsValidResourceID(sparkID) || !utils.IsValidResourceID(serverID) {
		return model.Deployment{}, errInvalidServerIdentity
	}

	data, err := os.ReadFile(filepath.Join(s.Directory, sparkID, serverID+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return model.Deployment{}, errDeploymentMissing
	}

	if err != nil {
		return model.Deployment{}, errDeploymentUnreadable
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
