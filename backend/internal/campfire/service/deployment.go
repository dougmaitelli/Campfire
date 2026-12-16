package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

// ErrDeploymentUnavailable means configuration could not reach the assigned node.
var ErrDeploymentUnavailable = errors.New("server configuration delivery unavailable")

// ConfigurationDispatcher delivers desired state through the placement-specific transport.
type ConfigurationDispatcher interface {
	Deploy(context.Context, string, model.Deployment) (model.ConfigurationReceipt, error)
}

// DeploymentService assembles saved configurations and dispatches them to their assigned node.
type DeploymentService struct {
	MaxUploadBytes   int64
	Servers          *ServerService
	Sparks           *SparkService
	Embers           *EmberService
	Remote           ConfigurationDispatcher
	Activity         *ActivityService
	Transfers        *TransferService
	Copies           *CopyService
	Backups          *BackupService
	History          *ResourceHistoryService
	gameState        *GameIntegrationService
	ObserveLogAlerts func(context.Context, string, string, *model.LogObservation) error
	Crashes          *repository.CrashRepository
	mu               sync.Mutex
	locks            map[string]*deliveryLock
	statuses         map[string]model.RuntimeStatus
	observed         map[string]time.Time
	statusSparks     map[string]string
	delivered        map[string]string
}

// WithGameState configures game state tracking before the service starts.
func (s *DeploymentService) WithGameState(games *GameIntegrationService) *DeploymentService {
	s.gameState = games
	return s
}

func (s *DeploymentService) guardServer(ctx context.Context, id string) error {
	if s.Servers == nil {
		return ErrDeploymentUnavailable
	}

	return s.Servers.store.GuardMutation(ctx, id)
}

type deliveryLock struct {
	gate  chan struct{}
	users int
}

// Sync delivers the saved definition without installing or starting a server.
func (s *DeploymentService) Sync(ctx context.Context, id string) (model.ConfigurationReceipt, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, err := s.lockServer(ctx, id)
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}
	defer release()

	return s.sync(ctx, id)
}

func (s *DeploymentService) sync(ctx context.Context, id string) (model.ConfigurationReceipt, error) {
	return s.deliverConfiguration(ctx, id, false, "")
}

// syncChanged reconciles saved edits independently of read-only status requests.
func (s *DeploymentService) syncChanged(ctx context.Context, id string) error {
	release, err := s.lockServer(ctx, id)
	if err != nil {
		return err
	}
	defer release()

	if err := s.guardServer(ctx, id); err != nil {
		if errors.Is(err, repository.ErrJobActive) {
			return nil
		}

		return err
	}

	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		return err
	}

	if server.EmberReviewRequired {
		return nil
	}

	_, err = s.deliverConfiguration(ctx, id, true, "")

	return err
}

func (s *DeploymentService) deliverConfiguration(ctx context.Context, id string, changedOnly bool, expectedRevision string) (model.ConfigurationReceipt, error) {
	if err := s.guardServer(ctx, id); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if err := ctx.Err(); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	node, err := s.Sparks.Get(ctx, server.SparkID)
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if node.Disabled {
		return model.ConfigurationReceipt{}, ErrDeploymentUnavailable
	}

	ctx, releaseDefinition, lockErr := holdDefinition(ctx, server.EmberID)
	if lockErr != nil {
		return model.ConfigurationReceipt{}, lockErr
	}
	defer releaseDefinition()

	ember, err := s.Embers.Get(ctx, server.EmberID)
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if ember.ServerNeedsEmberReview(server) {
		if expectedRevision != "" {
			return model.ConfigurationReceipt{}, errRuntimeRevisionChanged
		}

		return model.ConfigurationReceipt{}, validation.Detail(ErrInvalidServer, "deployment.review_required")
	}

	dispatch := s.Remote

	if dispatch == nil {
		return model.ConfigurationReceipt{}, ErrDeploymentUnavailable
	}

	deployment, err := model.NewDeployment(server.ID, server.ServerConfiguration, ember)
	if err != nil {
		return model.ConfigurationReceipt{}, errors.Join(ErrInvalidServer, err)
	}

	revision := model.DeploymentHash(deployment)
	// An Ember replacement can race the status check. Compare the exact
	// deployment being sent while both server and definition locks are held.
	if expectedRevision != "" && revision != expectedRevision {
		return model.ConfigurationReceipt{}, errRuntimeRevisionChanged
	}

	s.mu.Lock()
	delivered := s.delivered[id] == revision
	s.mu.Unlock()

	if changedOnly && delivered {
		if server.EmberHash != revision {
			if err := s.Servers.store.AcknowledgeConfiguration(ctx, server, revision); err != nil {
				return model.ConfigurationReceipt{}, err
			}
		}

		return model.ConfigurationReceipt{ServerID: id, Revision: revision}, nil
	}

	// A lost or invalid receipt can mean Spark already replaced its local
	// deployment. Don't let a later revert reuse the superseded cache entry.
	s.mu.Lock()
	delete(s.delivered, id)
	s.mu.Unlock()

	receipt, err := dispatch.Deploy(ctx, node.ID, deployment)
	if err != nil {
		return model.ConfigurationReceipt{}, errors.Join(ErrDeploymentUnavailable, err)
	}

	if receipt.ServerID != id || receipt.Revision != revision {
		return model.ConfigurationReceipt{}, validation.Detail(ErrDeploymentUnavailable, "deployment.invalid_receipt")
	}

	s.mu.Lock()
	if s.delivered == nil {
		s.delivered = make(map[string]string)
	}

	s.delivered[id] = revision
	s.mu.Unlock()

	if server.EmberHash != revision {
		if err := s.Servers.store.AcknowledgeConfiguration(ctx, server, revision); err != nil {
			return model.ConfigurationReceipt{}, err
		}
	}

	return receipt, nil
}
