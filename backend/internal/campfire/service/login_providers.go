package service

import (
	"context"
	"errors"
	"slices"

	"campfire/internal/campfire/database"
)

// loginProviders is the panel's small, immutable set of external provider IDs.
// Local login is evaluated separately because linking an admin can disable it.
type loginProviders []string

func (p loginProviders) enabled(id string) bool { return slices.Contains(p, id) }

func (p loginProviders) allows(id string, local bool) bool {
	if id == "" {
		return local
	}

	return p.enabled(id)
}

// ConfigureLoginProviders runs before serving requests. Collect every enabled
// provider before pruning: discovery of one must not revoke another's sessions.
func (s *AuthService) ConfigureLoginProviders(ctx context.Context, config OIDCConfig, additional ...string) (*OIDCService, error) {
	active := make(loginProviders, 0, len(additional)+1)
	for _, id := range additional {
		if id == "" || id == database.OIDCProvider || active.enabled(id) {
			return nil, errors.New("reserved or duplicate login provider ID")
		}

		active = append(active, id)
	}

	oidc, err := discoverOIDC(ctx, s, config)
	if err != nil {
		return nil, err
	}

	if oidc != nil {
		active = append(active, database.OIDCProvider)
	}

	disableLocal := oidc != nil && config.DisableLocal
	if err := s.store.PruneLoginProviders(ctx, active, disableLocal); err != nil {
		return nil, err
	}

	s.providers = active
	s.disableLocal = disableLocal
	s.autoLinkEmail = config.AutoLinkEmail

	return oidc, nil
}
