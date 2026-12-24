package service

import (
	"context"
	"slices"
	"strings"

	"campfire/internal/campfire/database"
)

type sessionUserAgentKey struct{}

// WithSessionUserAgent attaches bounded browser metadata to a new login.
func WithSessionUserAgent(ctx context.Context, agent string) context.Context {
	agent = strings.ToValidUTF8(agent, "")

	runes := []rune(agent)
	if len(runes) > 512 {
		agent = string(runes[:512])
	}

	return context.WithValue(ctx, sessionUserAgentKey{}, agent)
}

func sessionUserAgent(ctx context.Context) string {
	agent, _ := ctx.Value(sessionUserAgentKey{}).(string)
	return agent
}

// LoginSession exposes session metadata without credentials or stored token hashes.
type LoginSession struct {
	ID         string `json:"id"`
	UserAgent  string `json:"user_agent"`
	CreatedAt  int64  `json:"created_at"`
	LastSeenAt int64  `json:"last_seen_at"`
	ExpiresAt  int64  `json:"expires_at"`
	Current    bool   `json:"current"`
}

// Sessions lists usable logins for the browser owner authenticated by the caller.
func (s *AuthService) Sessions(ctx context.Context, current database.UserSession) ([]LoginSession, error) {
	sessions, err := s.store.Sessions(ctx, current, s.now())
	if err != nil {
		return nil, err
	}

	local, err := s.LocalLoginEnabled(ctx)
	if err != nil {
		return nil, err
	}

	var providers []string
	if slices.ContainsFunc(sessions, func(session database.UserSession) bool {
		return session.Provider != "" && session.Provider != database.OIDCProvider && session.Provider != current.Provider
	}) {
		providers, err = s.registry.liveIDs(ctx, s.NativeLoginEnabled())
		if err != nil {
			return nil, err
		}
	} else {
		if current.Provider != "" && current.Provider != database.OIDCProvider {
			providers = append(providers, current.Provider)
		}

		if s.NativeLoginEnabled() {
			providers = append(providers, database.OIDCProvider)
		}
	}

	if local {
		providers = append(providers, "")
	}

	result := make([]LoginSession, 0, len(sessions))
	for _, session := range sessions {
		if !slices.Contains(providers, session.Provider) {
			continue
		}

		result = append(result, LoginSession{ID: tokenHash(session.Hash), UserAgent: session.UserAgent, CreatedAt: session.CreatedAt, LastSeenAt: session.LastSeenAt, ExpiresAt: session.ExpiresAt, Current: session.Hash == current.Hash})
	}

	return result, nil
}

// RevokeSession resolves a listed ID even if the login has since expired or been pruned.
// Unknown IDs are harmless, including IDs belonging to another account.
func (s *AuthService) RevokeSession(ctx context.Context, token, id string) (bool, error) {
	current, _, err := s.Session(ctx, token)
	if err != nil {
		return false, err
	}

	hashes, err := s.store.RevocableSessionHashes(ctx, current.UserID)
	if err != nil {
		return false, err
	}

	for _, hash := range hashes {
		if tokenHash(hash) == id {
			return hash == current.Hash, s.store.RevokeOwnedSession(ctx, current.UserID, hash)
		}
	}

	return false, nil
}

// RevokeOtherSessions signs out the account's other browsers.
func (s *AuthService) RevokeOtherSessions(ctx context.Context, token string) error {
	current, _, err := s.Session(ctx, token)
	if err != nil {
		return err
	}

	return s.store.RevokeOtherSessions(ctx, current)
}
