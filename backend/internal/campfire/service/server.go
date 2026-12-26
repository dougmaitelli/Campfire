package service

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/events"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	"campfire/internal/shared/utils"
	"campfire/internal/shared/validation"
)

// Server errors describe invalid configurations and reservation conflicts.
var (
	ErrInvalidServer  = errors.New("invalid server configuration")
	ErrServerNotFound = errors.New("server not found")
	ErrServerConflict = repository.ErrServerConflict
	ErrServerActive   = errors.New("stop the server before changing its configuration")
	ErrEmberChanged   = errors.New("the Ember changed; reopen the server review")
)

// ServerStore persists server configurations and their reservations.
type ServerStore interface {
	ConsoleStore
	AvailablePorts(context.Context, model.Spark, string) ([]model.PortAllocation, error)
	Save(context.Context, model.Server, bool) error
	CreateWithPortAllocations(context.Context, model.Server, []model.ServerPort, events.Actor) error
	List(context.Context) ([]model.Server, error)
	ListVisible(context.Context, int64, bool) ([]model.Server, error)
	Get(context.Context, string) (model.Server, error)
	Delete(context.Context, string) error
	BeginDeletion(context.Context, string) error
	GuardMutation(context.Context, string) error
	AcknowledgeConfiguration(context.Context, model.Server, string) error
	UpdateRetainedReservation(context.Context, model.Server, *model.ReservationSnapshot) error
}

// ServerService validates configurations against current Ember definitions.
type ServerService struct {
	sparks  *SparkService
	store   ServerStore
	embers  *EmberService
	runtime serverEditGuard
}

// WithSparks enables validation against features reported by connected Sparks.
func (s *ServerService) WithSparks(sparks *SparkService) *ServerService {
	s.sparks = sparks
	return s
}

type serverEditGuard interface {
	beforeEdit(context.Context, string, model.ServerConfiguration, bool) (*serverEditLock, error)
}

// WithRuntimeGuard serializes edits with lifecycle and reservation changes.
func (s *ServerService) WithRuntimeGuard(guard serverEditGuard) *ServerService {
	s.runtime = guard
	return s
}

// NewServerService constructs the server application service.
func NewServerService(store ServerStore, embers *EmberService) *ServerService {
	return &ServerService{store: store, embers: embers}
}

// withCreationStores preserves the configured services but binds their database reads
// and writes to the same transaction as the new server's reservations.
func (s ServerService) withCreationStores(stores repository.ServerCreationStores) ServerService {
	embers := *s.embers
	embers.store = stores.Embers

	s.store, s.embers = stores.Servers, &embers
	if s.sparks != nil {
		sparks := *s.sparks
		sparks.store = stores.Sparks
		s.sparks = &sparks
	}

	return s
}

// Create validates configuration and reserves resources on the selected Spark.
func (s *ServerService) Create(ctx context.Context, input model.ServerConfiguration) (model.Server, error) {
	return s.CreateOwned(ctx, input, 0)
}

// CreateOwned assigns ownership in the same transaction as capacity reservation.
func (s *ServerService) CreateOwned(ctx context.Context, input model.ServerConfiguration, ownerID int64, allocateMappings ...int) (model.Server, error) {
	server := model.Server{ID: rand.Text(), ServerConfiguration: input, CreatedAt: time.Now().UTC()}
	server.OwnerUserID = ownerID

	return s.save(ctx, server, true, false, model.ServerConfiguration{}, allocateMappings...)
}

// Update changes a configuration while preserving placement and game identity.
func (s *ServerService) Update(ctx context.Context, id string, input model.ServerConfiguration) (model.Server, error) {
	var edit *serverEditLock

	if s.runtime != nil {
		lock, err := s.runtime.beforeEdit(ctx, id, input, false)
		if err != nil {
			return model.Server{}, err
		}
		defer lock.release()

		edit = lock
	}

	server, err := s.Get(ctx, id)
	if err != nil {
		return model.Server{}, err
	}

	if input.SparkID != server.SparkID || input.EmberID != server.EmberID {
		return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.immutable_placement")
	}

	input, err = s.preserveHiddenVariables(ctx, server, input)
	if err != nil {
		return model.Server{}, err
	}

	previous := server.ServerConfiguration
	server.ServerConfiguration = input

	edit.applyReservation(&server)

	return s.save(ctx, server, false, false, previous)
}

// preserveHiddenVariables hydrates omitted values from the locked server snapshot.
func (s *ServerService) preserveHiddenVariables(ctx context.Context, current model.Server, input model.ServerConfiguration) (model.ServerConfiguration, error) {
	if input.RestartPolicy == "" {
		input.RestartPolicy = current.RestartPolicy
	}

	ember, err := s.embers.Get(ctx, current.EmberID)
	if err != nil {
		return model.ServerConfiguration{}, err
	}

	input.Variables = maps.Clone(input.Variables)
	if input.Variables == nil {
		input.Variables = make(map[string]string)
	}

	visible := make(map[string]bool)
	for _, variable := range ember.Variables {
		visible[variable.Name] = !variable.Hidden
	}
	// Hidden values omitted by the editor must survive edits, including while
	// the latest Ember proposes changes to saved server values.
	for name, value := range current.Variables {
		if _, supplied := input.Variables[name]; !supplied && !visible[name] {
			input.Variables[name] = value
		}
	}

	return input, nil
}

// ApplyEmber reviews saved server values against the latest Ember. A nonempty
// revision pins the reviewed definition, not the server's deployed configuration.
// Execution changes are delivered separately, without restarting or installing.
func (s *ServerService) ApplyEmber(ctx context.Context, id string, input model.ServerConfiguration, revision string) (model.Server, error) {
	if s.runtime == nil {
		return model.Server{}, ErrDeploymentUnavailable
	}

	lock, err := s.runtime.beforeEdit(ctx, id, input, true)
	if err != nil {
		return model.Server{}, err
	}
	defer lock.release()

	server, err := s.Get(ctx, id)
	if err != nil {
		return model.Server{}, err
	}

	if input.EmberID != server.EmberID {
		if revision != "" {
			return model.Server{}, ErrEmberChanged
		}

		return model.Server{}, validation.Failure(ErrServerConflict, "server.config.ember_changed")
	}

	if input.SparkID != server.SparkID {
		return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.placement_mismatch")
	}

	ctx, releaseDefinition, lockErr := holdDefinition(ctx, server.EmberID)
	if lockErr != nil {
		return model.Server{}, lockErr
	}
	defer releaseDefinition()

	latest, err := s.embers.Get(ctx, server.EmberID)
	if err != nil {
		return model.Server{}, err
	}

	if revision != "" && revision != latest.Revision {
		return model.Server{}, ErrEmberChanged
	}

	if !latest.ServerNeedsEmberReview(server) {
		return model.Server{}, validation.Detail(ErrServerConflict, "server.config.already_current")
	}

	input.Variables = maps.Clone(input.Variables)
	if input.Variables == nil {
		input.Variables = make(map[string]string)
	}

	for _, variable := range latest.Variables {
		if _, supplied := input.Variables[variable.Name]; supplied || !variable.Hidden || !variable.Editable {
			continue
		}

		if value, exists := server.Variables[variable.Name]; exists {
			input.Variables[variable.Name] = value
		}
	}

	if input.RestartPolicy == "" {
		input.RestartPolicy = server.RestartPolicy
	}

	previous := server.ServerConfiguration
	server.ServerConfiguration = input

	lock.applyReservation(&server)

	return s.save(ctx, server, false, true, previous)
}

func (s *ServerService) save(ctx context.Context, server model.Server, create, reviewed bool, previous model.ServerConfiguration, allocateMappings ...int) (model.Server, error) {
	ctx, release, lockErr := holdDefinition(ctx, server.EmberID)
	if lockErr != nil {
		return model.Server{}, lockErr
	}
	defer release()

	if server.Ports == nil {
		server.Ports = []model.ServerPort{}
	}

	if !server.RestartPolicy.Valid() {
		return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.restart_policy")
	}

	server.RestartPolicy = server.RestartPolicy.Effective()
	if s.sparks != nil && server.RestartPolicy != model.RestartUnlessStopped && server.RestartPolicy != previous.RestartPolicy.Effective() {
		spark, err := s.sparks.Get(ctx, server.SparkID)
		if err != nil {
			return model.Server{}, err
		}

		if spark.Connected && spark.Protocol > 0 && !slices.Contains(spark.Capabilities, protocol.CapabilityRestartPolicy) {
			return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.spark_policy_unsupported")
		}
	}

	server.Name = strings.TrimSpace(server.Name)
	if server.Name == "" || !utf8.ValidString(server.Name) || utf8.RuneCountInString(server.Name) > limits.ResourceNameLength || strings.ContainsFunc(server.Name, unicode.IsControl) ||
		math.IsNaN(server.CPULimit) || math.IsInf(server.CPULimit, 0) || server.CPULimit < limits.ServerMinCPU || server.CPULimit > limits.MaxCPU ||
		server.MemoryMB < limits.MinMemoryMiB || server.MemoryMB > limits.MaxMemoryMiB || server.DiskMB < 0 || server.DiskMB > limits.MaxDiskMiB ||
		len(server.Ports) > limits.MaxServerPorts {
		return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.invalid_resources")
	}

	description, err := validateDescription(server.Description)
	if err != nil {
		return model.Server{}, validation.Detail(ErrInvalidServer, "diagnostic.cause", err)
	}

	server.Description = description
	if !utf8.ValidString(server.GameAddress) || utf8.RuneCountInString(server.GameAddress) > limits.GameAddressLength || strings.ContainsFunc(server.GameAddress, unicode.IsControl) {
		return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.public_address", limits.GameAddressLength)
	}

	ember, err := s.embers.Get(ctx, server.EmberID)
	if err != nil {
		return model.Server{}, err
	}

	if !create && !reviewed {
		current, err := s.Get(ctx, server.ID)
		if err != nil {
			return model.Server{}, err
		}

		if ember.ServerNeedsEmberReview(current) {
			if !model.SameRuntimeConfiguration(current.ServerConfiguration, server.ServerConfiguration) {
				return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.ember_review")
			}

			if err := s.store.Save(ctx, server, false); err != nil {
				return model.Server{}, err
			}

			return s.Get(ctx, server.ID)
		}
	}

	allowed := false

	for _, image := range ember.Images {
		if image == server.Image {
			allowed = true
		}
	}

	if !allowed {
		return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.disallowed_image")
	}

	server.StartupOverride = utils.NormalizeCRLF(server.StartupOverride)

	selection, _, err := ember.ServerStartup(server.ServerConfiguration)
	if err != nil {
		return model.Server{}, validation.Detail(ErrInvalidServer, "diagnostic.cause", err)
	}

	server.StartupCommand = selection

	validateTargets := create || !slices.Equal(previous.Ports, server.Ports)
	for i := range server.Ports {
		port := &server.Ports[i]

		ip, err := netip.ParseAddr(port.BindIP)
		if err != nil || ip.Zone() != "" || ip.IsMulticast() || port.HostPort < limits.MinPort || port.HostPort > limits.MaxPort || port.ContainerPort < limits.MinPort || port.ContainerPort > limits.MaxPort || (port.Protocol != model.NetworkTCP && port.Protocol != model.NetworkUDP) {
			return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.invalid_port")
		}

		if validateTargets && slices.ContainsFunc(server.Ports[:i], func(other model.ServerPort) bool {
			return other.ContainerPort == port.ContainerPort && other.Protocol == port.Protocol
		}) {
			return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.duplicate_port", port.ContainerPort, port.Protocol)
		}

		port.BindIP = ip.Unmap().String()
	}

	if server.Variables == nil {
		server.Variables = make(map[string]string)
	}

	known := make(map[string]bool, len(ember.Variables))
	for _, variable := range ember.Variables {
		known[variable.Name] = true

		value, supplied := server.Variables[variable.Name]
		if !supplied {
			value = variable.Default
		}

		if variable.ValidateValue(value) != nil || (!variable.Editable && value != variable.Default) {
			return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.invalid_variable", variable.Name)
		}

		server.Variables[variable.Name] = value
	}

	for key := range server.Variables {
		if !known[key] {
			return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.unknown_variable", key)
		}
	}

	var additions []model.ServerPort

	for i, index := range allocateMappings {
		if !create || index < 0 || index >= len(server.Ports) || slices.Contains(allocateMappings[:i], index) {
			return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.invalid_port")
		}

		port := server.Ports[index]
		if port.HostPort != port.ContainerPort || !slices.ContainsFunc(ember.RequiredPorts, func(p model.RequiredPort) bool {
			return p.Container == port.ContainerPort && p.Protocol == port.Protocol
		}) {
			return model.Server{}, validation.Detail(ErrInvalidServer, "server.config.invalid_port")
		}

		additions = append(additions, port)
	}

	if len(additions) > 0 {
		principal, ok := ctx.Value(actorKey{}).(Principal)
		if !ok || !principal.Allows(accessperm.SparksManage) {
			return model.Server{}, repository.ErrAccessDenied
		}

		err = s.store.CreateWithPortAllocations(ctx, server, additions, events.Actor{UserID: principal.UserID, Username: principal.Username, APITokenID: principal.APITokenID})
	} else {
		err = s.store.Save(ctx, server, create)
	}

	if err != nil {
		return model.Server{}, serverError(err)
	}

	return s.Get(ctx, server.ID)
}

func serverError(err error) error {
	switch {
	case errors.Is(err, repository.ErrServerNotFound):
		return ErrServerNotFound
	case errors.Is(err, repository.ErrServerConflict):
		return err
	case errors.Is(err, repository.ErrServerPlacement):
		return validation.Detail(ErrInvalidServer, "diagnostic.cause", err)
	default:
		return err
	}
}

// List returns saved server configurations.
func (s *ServerService) List(ctx context.Context) ([]model.Server, error) { return s.store.List(ctx) }

// EditorSpark returns a snapshot of selectable host bindings without exposing other servers.
func (s *ServerService) EditorSpark(ctx context.Context, spark model.Spark, excludeID string) (model.Spark, error) {
	free, err := s.store.AvailablePorts(ctx, spark, excludeID)
	spark.PortAllocations = free

	return spark, err
}

// ListVisible reads only servers assigned to the authenticated account.
func (s *ServerService) ListVisible(ctx context.Context, principal Principal) ([]model.Server, error) {
	return s.store.ListVisible(ctx, principal.UserID, principal.Admin)
}

// Get returns a server configuration.
func (s *ServerService) Get(ctx context.Context, id string) (model.Server, error) {
	server, err := s.store.Get(ctx, id)
	return server, serverError(err)
}

// Delete releases a server configuration's reservations.
func (s *ServerService) Delete(ctx context.Context, id string) error {
	return serverError(s.store.Delete(ctx, id))
}
