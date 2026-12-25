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
	ServerLockManager
	deliveryMu    sync.Mutex
	Servers       *ServerService
	Sparks        *SparkService
	Embers        *EmberService
	configuration ConfigurationDispatcher
	delivered     map[string]string
}

func (s *DeploymentService) guardServer(ctx context.Context, id string) error {
	if s.Servers == nil {
		return ErrDeploymentUnavailable
	}

	return s.Servers.store.GuardMutation(ctx, id)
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
	return s.deliverConfiguration(ctx, id, false)
}

// syncChanged reconciles saved edits independently of read-only status requests.
func (s *DeploymentService) syncChanged(ctx context.Context, id string) error {
	release, err := s.lockServer(ctx, id)
	if err != nil {
		return err
	}
	defer release()

	_, err = s.deliverConfiguration(ctx, id, true)

	return err
}

func (s *DeploymentService) deliverConfiguration(ctx context.Context, id string, background bool) (model.ConfigurationReceipt, error) {
	if err := s.guardServer(ctx, id); err != nil {
		if background && errors.Is(err, repository.ErrJobActive) {
			return model.ConfigurationReceipt{}, nil
		}

		return model.ConfigurationReceipt{}, err
	}

	if err := ctx.Err(); err != nil {
		return model.ConfigurationReceipt{}, err
	}

	server, err := s.Servers.Get(ctx, id)
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if background && server.EmberReviewRequired {
		return model.ConfigurationReceipt{}, nil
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
		return model.ConfigurationReceipt{}, validation.Detail(ErrInvalidServer, "deployment.review_required")
	}

	if s.configuration == nil {
		return model.ConfigurationReceipt{}, ErrDeploymentUnavailable
	}

	deployment, err := model.NewDeployment(server.ID, server.ServerConfiguration, ember)
	if err != nil {
		return model.ConfigurationReceipt{}, errors.Join(ErrInvalidServer, err)
	}

	revision := model.DeploymentHash(deployment)

	if background {
		// Another Panel can reserve the server during the read or definition
		// lock wait. Recheck before either acknowledging or sending.
		if err := s.guardServer(ctx, id); err != nil {
			return model.ConfigurationReceipt{}, err
		}

		if err := ctx.Err(); err != nil {
			return model.ConfigurationReceipt{}, err
		}

		s.deliveryMu.Lock()
		delivered := s.delivered[id] == revision
		s.deliveryMu.Unlock()

		if delivered {
			return s.acknowledgeDelivery(ctx, server, model.ConfigurationReceipt{ServerID: id, Revision: revision})
		}
	}

	return s.sendConfiguration(ctx, server, deployment, revision)
}

// Jobs protect both the server and Ember while staging a deployment. Record
// their receipts too, so the next command can use the deployment immediately.
func (s *DeploymentService) deployJobServer(ctx context.Context, deployment model.Deployment) error {
	server, err := s.Servers.Get(ctx, deployment.ServerID)
	if err != nil {
		return err
	}

	_, err = s.sendConfiguration(ctx, server, deployment, model.DeploymentHash(deployment))

	return err
}

// Dispatch without acknowledging placement: a transfer can stage a second
// deployment while the source is still authoritative.
func (s *DeploymentService) dispatchConfiguration(ctx context.Context, sparkID string, deployment model.Deployment, revision string) (model.ConfigurationReceipt, error) {
	receipt, err := s.configuration.Deploy(ctx, sparkID, deployment)
	if err != nil {
		return model.ConfigurationReceipt{}, err
	}

	if receipt.ServerID != deployment.ServerID || receipt.Revision != revision {
		return model.ConfigurationReceipt{}, validation.Detail(ErrDeploymentUnavailable, "deployment.invalid_receipt")
	}

	return receipt, nil
}

func (s *DeploymentService) sendConfiguration(ctx context.Context, server model.Server, deployment model.Deployment, revision string) (model.ConfigurationReceipt, error) {
	id := server.ID
	// A lost or invalid receipt can mean Spark already replaced its local
	// deployment. Don't let a later revert reuse the superseded cache entry.
	s.forgetDelivery(id)

	receipt, err := s.dispatchConfiguration(ctx, server.SparkID, deployment, revision)
	if err != nil {
		if !errors.Is(err, ErrDeploymentUnavailable) {
			err = errors.Join(ErrDeploymentUnavailable, err)
		}

		return model.ConfigurationReceipt{}, err
	}

	s.deliveryMu.Lock()
	if s.delivered == nil {
		s.delivered = make(map[string]string)
	}

	s.delivered[id] = revision
	s.deliveryMu.Unlock()

	return s.acknowledgeDelivery(ctx, server, receipt)
}

func (s *DeploymentService) acknowledgeDelivery(ctx context.Context, server model.Server, receipt model.ConfigurationReceipt) (model.ConfigurationReceipt, error) {
	// A reverted edit can match the cached deployment but still have a
	// pending allocation. Acknowledge both facts in the same transaction.
	if server.EmberHash != receipt.Revision || needsDeployment(server) {
		if err := s.Servers.store.AcknowledgeConfiguration(ctx, server, receipt.Revision); err != nil {
			return model.ConfigurationReceipt{}, err
		}
	}

	return receipt, nil
}
func (s *DeploymentService) forgetDelivery(id string) {
	s.deliveryMu.Lock()
	delete(s.delivered, id)
	s.deliveryMu.Unlock()
}
