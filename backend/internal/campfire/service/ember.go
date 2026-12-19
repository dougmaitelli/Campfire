package service

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"strings"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
	"campfire/internal/shared/validation"
)

// Ember errors describe invalid definitions and unknown imports.
var (
	ErrInvalidEmber  = errors.New("invalid Ember definition")
	ErrEmberNotFound = errors.New("ember not found")
)

// EmberStore persists current game definitions.
type EmberStore interface {
	Create(context.Context, model.Ember) error
	List(context.Context) ([]model.Ember, error)
	ProvisioningCatalog(context.Context, pagination.Request) (pagination.Page[model.ProvisioningItem], error)
	Get(context.Context, string) (model.Ember, error)
	Delete(context.Context, string) error
	Replace(context.Context, model.Ember) error
}

// EmberService stores current native definitions, including converted Egg imports.
type EmberService struct {
	store   EmberStore
	Updates *EmberUpdateService
}

// NewEmberService creates the game definition service.
func NewEmberService(store EmberStore) *EmberService { return &EmberService{store: store} }

// Delete removes an unused imported revision.
func (s *EmberService) Delete(ctx context.Context, id string) error {
	ctx, release, lockErr := holdDefinition(ctx, id)
	if lockErr != nil {
		return lockErr
	}
	defer release()

	err := s.store.Delete(ctx, id)
	if errors.Is(err, repository.ErrEmberNotFound) {
		return ErrEmberNotFound
	}

	return err
}

// Import validates a definition and assigns a stable identity.
func (s *EmberService) Import(ctx context.Context, ember model.Ember) (model.Ember, error) {
	if err := validateEmber(&ember); err != nil {
		return model.Ember{}, err
	}

	ember.ID = rand.Text()
	ember.Revision = ""

	if err := s.store.Create(ctx, ember); err != nil {
		return model.Ember{}, err
	}

	ember.Revision = model.EmberHash(ember)

	return ember, nil
}

func validateEmber(ember *model.Ember) error {
	ember.Name = strings.TrimSpace(ember.Name)
	ember.ArtURL = strings.TrimSpace(ember.ArtURL)
	ember.Startup = utils.NormalizeCRLF(ember.Startup)

	// Import and Replace receive shallow copies of the caller's definition.
	cloned := false

	for name, command := range ember.StartupCommands {
		if normalized := utils.NormalizeCRLF(command); normalized != command {
			if !cloned {
				ember.StartupCommands = maps.Clone(ember.StartupCommands)
				cloned = true
			}

			ember.StartupCommands[name] = normalized
		}
	}

	if i := ember.Installer; i != nil {
		if script := utils.NormalizeCRLF(i.Script); script != i.Script {
			installer := *i
			installer.Script = script
			ember.Installer = &installer
		}
	}

	for index := range ember.RequiredPorts {
		ember.RequiredPorts[index].Description = strings.TrimSpace(ember.RequiredPorts[index].Description)
	}

	if err := ember.Validate(); err != nil {
		return validation.Detail(ErrInvalidEmber, "diagnostic.cause", err)
	}

	if len(ember.Variables) > 128 || len(ember.Images) > 32 || strings.TrimSpace(ember.Startup) == "" && len(ember.StartupCommands) == 0 {
		return validation.Detail(ErrInvalidEmber, "ember.definition.invalid_limits_or_startup")
	}

	// Validate the source schema before projecting supported older inputs into
	// the same current model used by readers and the editor.
	*ember = ember.Normalized()

	return nil
}

// ProvisioningCatalog pages selectable IDs without deserializing template bodies.
func (s *EmberService) ProvisioningCatalog(ctx context.Context, page pagination.Request) (pagination.Page[model.ProvisioningItem], error) {
	return s.store.ProvisioningCatalog(ctx, page)
}

// ProvisioningChoices resolves one selected template without calculating its revision hash.
func (s *EmberService) ProvisioningChoices(ctx context.Context, id string) (model.EmberChoices, error) {
	ember, err := s.get(ctx, id)
	if err != nil {
		return model.EmberChoices{}, err
	}

	return ember.ProvisioningChoices(), nil
}

// List returns imported definitions.
func (s *EmberService) List(ctx context.Context) ([]model.Ember, error) {
	items, err := s.store.List(ctx)
	for i := range items {
		items[i] = items[i].Normalized()
		items[i].Revision = model.EmberHash(items[i])
	}

	return items, err
}

// Get returns a pinned definition.
func (s *EmberService) Get(ctx context.Context, id string) (model.Ember, error) {
	ember, err := s.get(ctx, id)
	if err == nil {
		ember.Revision = model.EmberHash(ember)
	}

	return ember, err
}

func (s *EmberService) get(ctx context.Context, id string) (model.Ember, error) {
	ember, err := s.store.Get(ctx, id)
	if errors.Is(err, repository.ErrEmberNotFound) {
		return model.Ember{}, ErrEmberNotFound
	}

	return ember.Normalized(), err
}

// Replace updates the one local definition while retaining its stable identity.
func (s *EmberService) Replace(ctx context.Context, id string, ember model.Ember) (model.Ember, error) {
	ctx, release, lockErr := holdDefinition(ctx, id)
	if lockErr != nil {
		return model.Ember{}, lockErr
	}
	defer release()

	if err := validateEmber(&ember); err != nil {
		return model.Ember{}, err
	}

	ember.ID, ember.Revision = id, ""
	if err := s.store.Replace(ctx, ember); err != nil {
		return model.Ember{}, err
	}

	ember.Revision = model.EmberHash(ember)

	return ember, nil
}
