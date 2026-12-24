package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
)

// Provider selection and availability errors never imply an expired session.
var (
	ErrLoginSelection   = errors.New("missing provider revision")
	ErrLoginChanged     = errors.New("login provider changed")
	ErrLoginNotFound    = errors.New("unknown login provider")
	ErrLoginUnavailable = errors.New("login provider unavailable")
)

// LoginSource contributes live registrations. Listing must be local: a provider
// outage must never prevent loading the sign-in or recovery screen.
type LoginSource interface {
	registrations(context.Context, *repository.AuthRepository) ([]loginRegistration, error)
	active(context.Context, *repository.AuthRepository, string) (bool, error)
}

type loginRegistration struct {
	option    LoginOption
	authority repository.LoginAuthority
	discover  func(context.Context) (beginLogin, error)
}

const nativeLoginID = "oidc"

// LoginOption describes a sign-in choice and its capabilities for this session.
type LoginOption struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Issuer        string `json:"issuer,omitempty"`
	Revision      string `json:"revision,omitempty"`
	Linked        bool   `json:"linked"`
	AutoLinkEmail bool   `json:"auto_link_email"`
}

type loginRegistry struct {
	store   *repository.AuthRepository
	native  *loginEntry
	sources []LoginSource
	mu      sync.Mutex
	entries map[string]*loginEntry
}

type loginEntry struct {
	loginRegistration
	mu    sync.Mutex
	ready atomic.Pointer[browserLogin]
}

// WithLoginSource registers a live source before ConfigureLoginProviders.
func (s *AuthService) WithLoginSource(source LoginSource) *AuthService {
	s.registry.sources = append(s.registry.sources, source)
	return s
}

// NativeLoginEnabled reports whether the built-in OIDC provider is registered.
func (s *AuthService) NativeLoginEnabled() bool { return s.registry.native != nil }

// ConfigureLoginProviders runs before serving requests. Collect every enabled
// provider before pruning: discovery of one must not revoke another's sessions.
func (s *AuthService) ConfigureLoginProviders(ctx context.Context, config OIDCConfig) error {
	_, err := s.configureLoginProviders(ctx, config)
	return err
}

func (s *AuthService) configureLoginProviders(ctx context.Context, config OIDCConfig) (*browserLogin, error) {
	begin, err := discoverOIDC(ctx, config, oidcSettings{profile: true, callback: "/api/v1/auth/oidc/callback", client: &http.Client{Timeout: 15 * time.Second}})
	if err != nil {
		return nil, err
	}

	var native *browserLogin

	if begin != nil {
		policy := repository.OIDCAccountOptions{AutoLinkEmail: config.AutoLinkEmail, DisableLocal: config.DisableLocal}
		native = s.bindLogin(repository.NativeOIDCAuthority(policy), begin)
	}

	keep, err := s.registry.liveIDs(ctx, native != nil)
	if err != nil {
		return nil, err
	}

	disableLocal := native != nil && config.DisableLocal
	if err := s.store.PruneLoginProviders(ctx, keep, disableLocal); err != nil {
		return nil, err
	}

	s.registry.native = nil
	if native != nil {
		entry := &loginEntry{loginRegistration: loginRegistration{
			option:    LoginOption{ID: nativeLoginID, Name: "OpenID Connect", AutoLinkEmail: config.AutoLinkEmail},
			authority: native.authority,
		}}
		entry.ready.Store(native)
		s.registry.native = entry
	}

	s.registry.entries = nil
	s.disableLocal = disableLocal
	s.autoLinkEmail = config.AutoLinkEmail

	return native, nil
}

func (r *loginRegistry) registrations(ctx context.Context) ([]loginRegistration, error) {
	var result []loginRegistration

	for _, source := range r.sources {
		items, err := source.registrations(ctx, r.store)
		if err != nil {
			return nil, err
		}

		result = append(result, items...)
	}

	seen := make(map[string]bool, len(result))
	for _, item := range result {
		id := item.option.ID

		provider := item.authority.ProviderID()
		if id == "" || id == nativeLoginID || seen[id] || provider == "" || provider == database.OIDCProvider || item.option.Revision == "" || item.discover == nil {
			return nil, errors.New("invalid or duplicate login registration")
		}

		seen[id] = true
	}

	return result, nil
}

func (r *loginRegistry) liveIDs(ctx context.Context, native bool) ([]string, error) {
	items, err := r.registrations(ctx)
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(items)+1)
	if native {
		ids = append(ids, database.OIDCProvider)
	}

	for _, item := range items {
		ids = append(ids, item.authority.ProviderID())
	}

	return ids, nil
}

func (s *AuthService) providerActive(ctx context.Context, provider string) (bool, error) {
	switch provider {
	case "":
		return s.LocalLoginEnabled(ctx)
	case database.OIDCProvider:
		return s.NativeLoginEnabled(), nil
	}

	for _, source := range s.registry.sources {
		active, err := source.active(ctx, s.store, provider)
		if err != nil || active {
			return active, err
		}
	}

	return false, nil
}

// LoginChoices lists providers without discovery. A zero user ID means signed out.
func (s *AuthService) LoginChoices(ctx context.Context, userID int64, includeAdditional bool) ([]LoginOption, error) {
	var items []loginRegistration
	if native := s.registry.native; native != nil {
		items = append(items, native.loginRegistration)
	}

	if includeAdditional {
		additional, err := s.registry.registrations(ctx)
		if err != nil {
			// Only presentation is optional. Startup, authorization and callbacks
			// must still reject an incomplete registration snapshot.
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}

			slog.WarnContext(ctx, "could not list additional sign-in providers")
		} else {
			items = append(items, additional...)
		}
	}

	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.authority.ProviderID()
	}

	linked, err := s.store.LinkedProviders(ctx, userID, ids...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		// Never offer a link merely because we couldn't check whether it exists.
		slog.WarnContext(ctx, "could not determine linked sign-in providers")

		return nil, nil
	}

	options := make([]LoginOption, len(items))
	for i, item := range items {
		option := item.option
		option.Linked = linked[ids[i]]
		option.AutoLinkEmail = userID > 0 && option.AutoLinkEmail
		options[i] = option
	}

	return options, nil
}

// StartLogin starts sign-in or, with a browser token, an explicit account link.
func (s *AuthService) StartLogin(ctx context.Context, id, revision, linkToken string, options LoginStartOptions) (string, string, error) {
	if id != "" && revision == "" {
		return "", "", ErrLoginSelection
	}

	provider, err := s.resolveLogin(ctx, id, revision)
	if err != nil {
		return "", "", err
	}

	return provider.Start(ctx, linkToken, options)
}

// CompleteLogin redeems a pending flow only at the selected registration.
func (s *AuthService) CompleteLogin(ctx context.Context, id, cookie, state, code string) (BrowserLoginResult, error) {
	provider, err := s.resolveLogin(ctx, id, "")
	if err != nil {
		return BrowserLoginResult{}, err
	}

	return provider.Complete(ctx, cookie, state, code)
}

func (s *AuthService) resolveLogin(ctx context.Context, id, revision string) (*browserLogin, error) {
	entry, err := s.registry.lookup(ctx, id)
	if err != nil {
		return nil, err
	}

	if entry == nil {
		return nil, ErrLoginNotFound
	}

	if revision != "" && revision != entry.option.Revision {
		return nil, ErrLoginChanged
	}

	if ready := entry.ready.Load(); ready != nil {
		return ready, nil
	}
	// Callbacks never initiate discovery. Concurrent starts don't queue
	// behind an unreachable issuer or block other providers.
	if revision == "" || !entry.mu.TryLock() {
		return nil, ErrLoginUnavailable
	}
	defer entry.mu.Unlock()

	if ready := entry.ready.Load(); ready != nil {
		return ready, nil
	}

	begin, err := entry.discover(ctx)
	if err != nil || begin == nil {
		return nil, ErrLoginUnavailable
	}

	provider := s.bindLogin(entry.authority, begin)
	entry.ready.Store(provider)

	return provider, nil
}

func (r *loginRegistry) lookup(ctx context.Context, id string) (*loginEntry, error) {
	if id == "" {
		return r.native, nil
	}

	// Read and publish under the same lock so an old snapshot cannot evict
	// pending attempts belonging to a newer generation.
	r.mu.Lock()
	defer r.mu.Unlock()

	items, err := r.registrations(ctx)
	if err != nil {
		return nil, err
	}

	current := make(map[string]*loginEntry, len(items))
	for _, item := range items {
		key := item.option.ID

		entry := r.entries[key]
		if entry == nil || entry.option.Revision != item.option.Revision || entry.authority.ProviderID() != item.authority.ProviderID() {
			entry = &loginEntry{loginRegistration: item}
		}

		current[key] = entry
	}

	r.entries = current

	return current[id], nil
}
