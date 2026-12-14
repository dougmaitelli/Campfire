// Package service provides application behavior independent of HTTP handlers.
package service

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/shared/sparkrelease"
)

// Spark errors describe validation, lookup, and registration conflicts.
var (
	ErrInvalidSpark       = errors.New("name must contain 1–100 characters without control characters")
	ErrSparkNotFound      = errors.New("spark not found")
	ErrSparkConflict      = errors.New("a Spark with that name already exists")
	ErrInvalidDescription = errors.New("description must contain at most 1000 characters, without control characters except newlines and tabs")
	ErrEmptySparkUpdate   = errors.New("provide at least one mutable Spark field")
	ErrSparkReservations  = errors.New("spark changes would invalidate existing server reservations")
	ErrInvalidSettings    = errors.New("invalid Spark capacity or networking settings")
)

// SparkStore is the persistence boundary used by the service.
type SparkStore interface {
	Create(context.Context, model.Spark) error
	List(context.Context) ([]model.Spark, error)
	ListProvisioning(context.Context, repository.ProvisioningScope) ([]model.Spark, error)
	ProvisioningCatalog(context.Context, repository.ProvisioningScope, pagination.Request) (pagination.Page[model.ProvisioningItem], error)
	Get(context.Context, string) (model.Spark, error)
	Update(context.Context, string, model.SparkChanges) (model.Spark, error)
	Delete(context.Context, string) error
}

// Delete removes an empty Spark and immediately closes its authenticated session.
func (s *SparkService) Delete(ctx context.Context, id string) error {
	if s.registry != nil {
		s.registry.mu.Lock()
		defer s.registry.mu.Unlock()
	}

	if err := s.store.Delete(ctx, id); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return ErrSparkNotFound
		}

		return err
	}

	if s.registry != nil {
		s.registry.RemoveSpark(id)
	} else if controller, ok := s.connectivity.(interface{ Disconnect(string) }); ok {
		controller.Disconnect(id)
	}

	return nil
}

// SparkConnectivity supplies live runtime connection state.
type SparkConnectivity interface {
	Connected(string) bool
}

// Locally hosted Sparks follow panel registrations instead of authenticating
// over the network. Disabling disconnects a session; removal retires the host.
type sparkRegistry interface {
	SetSparkDisabled(string, bool)
	RemoveSpark(string)
}

// Transaction-bound service copies share the same local registry. Keep its
// session notifications in registration commit order without serializing remote Sparks.
type localSparkRegistry struct {
	sparkRegistry
	mu sync.Mutex
}

// SparkService validates and registers game server nodes.
type SparkService struct {
	Updates      *SparkUpdateService
	store        SparkStore
	connectivity SparkConnectivity
	registry     *localSparkRegistry
}

// CreateSparkInput contains the operator-supplied registration fields.
type CreateSparkInput struct {
	model.SparkSettings
	Name        string `json:"name"`
	Description string `json:"description"`
	Disabled    bool   `json:"disabled"`
}

// UpdateSparkInput contains mutable operator fields; nil means unchanged.
type UpdateSparkInput = model.SparkChanges

// NewSparkService constructs the Spark application service.
func NewSparkService(store SparkStore, connectivity SparkConnectivity) *SparkService {
	s := &SparkService{store: store, connectivity: connectivity}
	if registry, ok := connectivity.(sparkRegistry); ok {
		s.registry = &localSparkRegistry{sparkRegistry: registry}
	}

	return s
}

// Create validates input and assigns the identifier and creation timestamp.
func (s *SparkService) Create(ctx context.Context, input CreateSparkInput) (model.Spark, error) {
	name, err := validateSparkName(input.Name)
	if err != nil {
		return model.Spark{}, err
	}

	description, err := validateDescription(input.Description)
	if err != nil {
		return model.Spark{}, err
	}

	spark := model.Spark{
		SparkSettings: input.SparkSettings,
		ID:            rand.Text(), Name: name, CreatedAt: time.Now().UTC(),
		Description: description, Disabled: input.Disabled,
	}
	if err := validateSettings(&spark.SparkSettings); err != nil {
		return model.Spark{}, err
	}

	if s.registry != nil {
		s.registry.mu.Lock()
		defer s.registry.mu.Unlock()
	}

	if err := s.store.Create(ctx, spark); err != nil {
		if errors.Is(err, repository.ErrConflict) {
			return model.Spark{}, ErrSparkConflict
		}

		return model.Spark{}, err
	}

	if s.registry != nil {
		s.registry.SetSparkDisabled(spark.ID, spark.Disabled)
	}

	return s.withConnectivity(spark, false), nil
}

// List returns registered nodes.
func (s *SparkService) List(ctx context.Context) ([]model.Spark, error) {
	return s.withFleetConnectivity(s.store.List(ctx))
}

func (s *SparkService) withFleetConnectivity(sparks []model.Spark, err error) ([]model.Spark, error) {
	if err != nil {
		return nil, err
	}

	for i := range sparks {
		sparks[i] = s.withConnectivity(sparks[i], false)
	}

	return sparks, nil
}

// Provisioning returns selectable destinations with current connectivity and free ports.
func (s *SparkService) Provisioning(ctx context.Context, principal Principal) ([]model.Spark, error) {
	return s.provisioning(ctx, principal, "")
}

func provisioningScope(principal Principal) repository.ProvisioningScope {
	return repository.ProvisioningScope{UserID: principal.UserID, RoleID: principal.RoleID, Admin: principal.Admin, IncludeConfiguredPorts: principal.Allows(accessperm.SparksManage)}
}

// ProvisioningCatalog counts and pages only destinations this creator can select.
func (s *SparkService) ProvisioningCatalog(ctx context.Context, principal Principal, page pagination.Request) (pagination.Page[model.ProvisioningItem], error) {
	if !principal.Allows(accessperm.ServersCreate) {
		return pagination.New[model.ProvisioningItem](nil, page, 0), nil
	}

	return s.store.ProvisioningCatalog(ctx, provisioningScope(principal), page)
}

// ProvisioningSpark resolves an eligible destination and its currently free ranges.
func (s *SparkService) ProvisioningSpark(ctx context.Context, principal Principal, id string) (model.Spark, error) {
	if id == "" {
		return model.Spark{}, ErrSparkNotFound
	}

	sparks, err := s.provisioning(ctx, principal, id)
	if err != nil {
		return model.Spark{}, err
	}

	if len(sparks) == 0 {
		return model.Spark{}, ErrSparkNotFound
	}

	return sparks[0], nil
}

func (s *SparkService) provisioning(ctx context.Context, principal Principal, id string) ([]model.Spark, error) {
	if !principal.Allows(accessperm.ServersCreate) {
		return []model.Spark{}, nil
	}

	scope := provisioningScope(principal)
	scope.SparkID = id

	return s.withFleetConnectivity(s.store.ListProvisioning(ctx, scope))
}

// Get returns a registered node or ErrSparkNotFound.
func (s *SparkService) Get(ctx context.Context, id string) (model.Spark, error) {
	return s.get(ctx, id, false)
}

// Details includes the per-capability version report for the inspection view.
func (s *SparkService) Details(ctx context.Context, id string) (model.Spark, error) {
	return s.get(ctx, id, true)
}

func (s *SparkService) get(ctx context.Context, id string, includeReport bool) (model.Spark, error) {
	spark, err := s.store.Get(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return model.Spark{}, ErrSparkNotFound
	}

	if err != nil {
		return model.Spark{}, err
	}

	return s.withConnectivity(spark, includeReport), nil
}

// Update changes operator fields without changing node identity.
func (s *SparkService) Update(ctx context.Context, id string, input UpdateSparkInput) (model.Spark, error) {
	if input.Name == nil && input.Description == nil && input.Disabled == nil && input.GameAddress == nil && input.CPULimit == nil && input.MemoryMB == nil && input.DiskMB == nil && input.PortAllocations == nil {
		return model.Spark{}, ErrEmptySparkUpdate
	}

	if input.Name != nil {
		name, err := validateSparkName(*input.Name)
		if err != nil {
			return model.Spark{}, err
		}

		input.Name = &name
	}

	if input.Description != nil {
		description, err := validateDescription(*input.Description)
		if err != nil {
			return model.Spark{}, err
		}

		input.Description = &description
	}

	if err := validateChanges(&input); err != nil {
		return model.Spark{}, err
	}

	if input.Disabled != nil && s.registry != nil {
		s.registry.mu.Lock()
		defer s.registry.mu.Unlock()
	}

	spark, err := s.store.Update(ctx, id, input)
	if errors.Is(err, repository.ErrConflict) {
		return model.Spark{}, ErrSparkConflict
	}

	if errors.Is(err, repository.ErrSparkReservations) {
		return model.Spark{}, ErrSparkReservations
	}

	if errors.Is(err, repository.ErrNotFound) {
		return model.Spark{}, ErrSparkNotFound
	}

	if err == nil {
		if s.registry != nil {
			if input.Disabled != nil {
				s.registry.SetSparkDisabled(spark.ID, spark.Disabled)
			}
		} else if controller, ok := s.connectivity.(interface{ Disconnect(string) }); ok && spark.Disabled {
			controller.Disconnect(spark.ID)
		}
	}

	return s.withConnectivity(spark, false), err
}

func (s *SparkService) withConnectivity(spark model.Spark, includeReport bool) model.Spark {
	var advertised []string

	if !spark.Disabled && s.connectivity != nil {
		switch features := s.connectivity.(type) {
		case interface {
			SparkFeatureReport(string) (int, string, []string, []string)
		}:
			spark.Protocol, spark.AgentVersion, spark.Capabilities, advertised = features.SparkFeatureReport(spark.ID)
			spark.Connected = spark.Protocol > 0
		case interface {
			SparkFeatures(string) (int, string, []string)
		}:
			spark.Protocol, spark.AgentVersion, spark.Capabilities = features.SparkFeatures(spark.ID)
			spark.Connected = spark.Protocol > 0
			advertised = spark.Capabilities
		default:
			spark.Connected = s.connectivity.Connected(spark.ID)
		}
	}

	spark.RemoteUpdateSupported = protocol.RequireCommand(spark.Capabilities, protocol.Command{Name: protocol.UpdateSpark}) == nil
	spark.RestartPolicySupported = slices.Contains(spark.Capabilities, protocol.CapabilityRestartPolicy)

	if includeReport {
		spark.CapabilityReport = protocol.CapabilityReport(spark.Connected, spark.Capabilities, advertised)
	}

	if s.Updates != nil {
		spark.LatestAgentVersion = s.Updates.Status().LatestVersion
		spark.AgentUpdateAvailable = spark.Connected && sparkrelease.UpdateAvailable(spark.AgentVersion, spark.LatestAgentVersion)
	}

	return spark
}

func validateSparkName(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || !utf8.ValidString(value) || utf8.RuneCountInString(value) > 100 || strings.ContainsFunc(value, unicode.IsControl) {
		return "", ErrInvalidSpark
	}

	return value, nil
}

func validateDescription(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limits.DescriptionLength ||
		strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
		return "", ErrInvalidDescription
	}

	return value, nil
}
