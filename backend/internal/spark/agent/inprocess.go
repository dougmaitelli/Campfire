//go:build !production

package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"time"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
)

// InProcessSession replaces the wire and game socket in development. Commands
// still use the agent's negotiated dispatcher, admission rules and saved state.
type InProcessSession struct {
	store        *ConfigurationStore
	id           string
	capabilities []string
	logs         diagnosticLogs
	reader       chan struct{}
	consoles     chan struct{}
}

// NewInProcessSession negotiates a local session using the supplied host sampler.
func NewInProcessSession(store *ConfigurationStore, id string, sample func(string) *model.SparkDiagnostics) (*InProcessSession, error) {
	// The local game endpoint delivers frames directly (PublishGame), even if
	// a particular game never publishes. Off-host downloads are unavailable.
	offered := slices.DeleteFunc(store.capabilities(), func(c string) bool { return c == protocol.CapabilityBackupRemote })
	offered = append(offered, protocol.CapabilityGameIntegration)

	version, capabilities, err := protocol.Negotiate(protocol.Message{Protocol: protocol.ProtocolVersion, MinimumProtocol: protocol.MinimumProtocolVersion, Capabilities: offered})
	if err != nil {
		return nil, err
	}

	store.sampleHost = sample
	store.NegotiatedProtocol = version
	s := &InProcessSession{
		store: store, id: id, capabilities: capabilities,
		reader: make(chan struct{}, 1), consoles: make(chan struct{}, limits.ConsoleStreamsPerSpark),
	}
	_ = s.logs.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "Spark connected", 0))

	return s, nil
}

// Capabilities returns a copy of the negotiated feature list.
func (s *InProcessSession) Capabilities() []string { return slices.Clone(s.capabilities) }

// Require checks that the session negotiated every requested feature.
func (s *InProcessSession) Require(required ...string) error {
	return protocol.Require(s.capabilities, required...)
}

// Execute applies agent admission and deadline checks before dispatching a command.
func (s *InProcessSession) Execute(ctx context.Context, cmd protocol.Command) (protocol.CommandResponse, error) {
	select {
	case s.reader <- struct{}{}:
	case <-ctx.Done():
		return protocol.CommandResponse{}, ctx.Err()
	}

	if err := ctx.Err(); err != nil {
		<-s.reader
		return protocol.CommandResponse{}, err
	}

	// Like the wire reader, admit one command at a time and keep the reader
	// through inline execution. A worker holds its store slot instead.
	release, refusal := s.store.admit(cmd)
	if release == nil {
		defer func() { <-s.reader }()
	} else {
		<-s.reader

		defer release()
	}

	if refusal != nil {
		return protocol.CommandResponse{ID: cmd.ID, Error: refusal}, refusal
	}

	reply := s.store.executeNegotiated(ctx, s.id, cmd, s.capabilities)
	if reply.ID != cmd.ID || !reply.HasExactlyOneResult() {
		return protocol.CommandResponse{}, errors.New("invalid in-process command response")
	}

	if reply.Error != nil {
		return reply, reply.Error
	}

	return reply, nil
}

// Console streams the saved server's installer or game output.
func (s *InProcessSession) Console(ctx context.Context, server string, emit func(model.ConsoleEvent) error) error {
	return s.openConsole(ctx, server, nil, emit)
}

// SparkLogs streams this session's diagnostic log.
func (s *InProcessSession) SparkLogs(ctx context.Context, emit func(model.ConsoleEvent) error) error {
	if err := s.Require(protocol.CapabilityDiagnostics); err != nil {
		return err
	}

	return s.openConsole(ctx, "", &s.logs, emit)
}

func (s *InProcessSession) openConsole(ctx context.Context, server string, logs *diagnosticLogs, emit func(model.ConsoleEvent) error) error {
	if err := s.Require(protocol.CapabilityConsole); err != nil {
		return err
	}

	select {
	case s.consoles <- struct{}{}:
		defer func() { <-s.consoles }()
	default:
		return errors.New("spark console stream limit reached")
	}

	return s.store.consoleSession(ctx, s.id, server, logs, emit)
}

// Deployment returns only validated configuration owned by the addressed node.
func (s *ConfigurationStore) Deployment(id, server string) (model.Deployment, error) {
	return s.savedDeployment(id, server)
}

// PublishGame checks local placement and validates the payload before forwarding it.
func (s *InProcessSession) PublishGame(ctx context.Context, server string, p model.GamePublication, receive func(context.Context, string, protocol.GameFrame) error) error {
	if !s.store.savedGame(s.id, server) {
		return errors.New("game integration disabled or server not assigned to this Spark")
	}

	if err := p.Validate(); err != nil {
		return err
	}

	return receive(ctx, s.id, protocol.GameFrame{ID: rand.Text(), ServerID: server, Publication: p})
}
