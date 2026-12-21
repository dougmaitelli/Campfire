package service

import (
	"campfire/internal/shared/validation"
	"context"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

// APITokenScopes lists platform and server permissions available to tokens.
var APITokenScopes = func() []model.PermissionID {
	platform := []model.PermissionID{
		accessperm.AllAccess, accessperm.ServersCreate, accessperm.ServersManageAll, accessperm.SparksManage,
		accessperm.EmbersManage, accessperm.UsersManage, accessperm.RolesManage, accessperm.AuditView,
		accessperm.NotificationsRead, accessperm.NotificationsWrite, accessperm.NotificationsManage,
	}
	server := accessperm.TokenCatalog()
	scopes := slices.Grow(platform, len(server))

	for _, item := range server {
		scopes = append(scopes, item.ID)
	}

	return scopes
}()

// CreateAPIToken returns a secret exactly once. Scopes restrict live user access
// and cannot independently grant any platform permission or server membership.
func (s *AuthService) CreateAPIToken(ctx context.Context, principal Principal, name string, days int, scopes []model.PermissionID, allowedIPs ...string) (database.APIToken, string, error) {
	name = strings.TrimSpace(name)

	if principal.APITokenID != 0 {
		return database.APIToken{}, "", repository.ErrAccessDenied
	}

	if err := s.requireRecentAuth(principal.recentAuthUntil); err != nil {
		return database.APIToken{}, "", err
	}

	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) || days < 1 || days > 365 || len(scopes) < 1 || len(scopes) > len(APITokenScopes) {
		return database.APIToken{}, "", repository.ErrAccessInput
	}

	scopes = slices.Clone(scopes)
	slices.Sort(scopes)

	scopes = slices.Compact(scopes)
	for _, scope := range scopes {
		if !slices.Contains(APITokenScopes, scope) {
			return database.APIToken{}, "", repository.ErrAccessInput
		}
	}

	if slices.Contains(scopes, accessperm.AllAccess) && len(scopes) != 1 {
		return database.APIToken{}, "", repository.ErrAccessInput
	}

	for _, scope := range scopes {
		if strings.HasPrefix(string(scope), "server.") && scope != accessperm.ServerView && !slices.Contains(scopes, accessperm.ServerView) {
			return database.APIToken{}, "", repository.ErrAccessInput
		}
	}

	prefixes, err := tokenPrefixes(allowedIPs)
	if err != nil {
		return database.APIToken{}, "", err
	}

	scopes = accessperm.Expand(scopes)
	raw := "cf_" + authToken()
	now := s.now()

	token := database.APIToken{UserID: principal.UserID, CredentialVersion: principal.CredentialVersion, Name: name, Hash: tokenHash(raw), Prefix: raw[:11], Scopes: scopes, AllowedIPs: prefixes, CreatedAt: now.Unix(), ExpiresAt: now.Add(time.Duration(days) * limits.Day).Unix()}
	if err := s.store.CreateAPIToken(ctx, &token, now); err != nil {
		return database.APIToken{}, "", err
	}

	return token, raw, nil
}

// tokenPrefixes accepts individual IPs or network CIDRs, never hostnames or zones.
func tokenPrefixes(values []string) ([]netip.Prefix, error) {
	if len(values) > 64 {
		return nil, validation.Detail(repository.ErrAccessInput, "token.allowlist.range_limit")
	}

	var result []netip.Prefix

	for index, value := range values {
		value = strings.TrimSpace(value)

		p, err := netip.ParsePrefix(value)
		if err != nil {
			ip, e := netip.ParseAddr(value)
			if e != nil || ip.Zone() != "" {
				return nil, validation.Detail(repository.ErrAccessInput, "token.allowlist.invalid_range", index+1)
			}

			ip = ip.Unmap()
			p = netip.PrefixFrom(ip, ip.BitLen())
		} else if p.Addr().Is4In6() {
			if p.Bits() < 96 {
				return nil, validation.Detail(repository.ErrAccessInput, "token.allowlist.mapped_ipv4", index+1)
			}

			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}

		p = p.Masked()
		if !slices.Contains(result, p) {
			result = append(result, p)
		}
	}

	return result, nil
}

// APITokens lists only the caller's unexpired token metadata.
func (s *AuthService) APITokens(ctx context.Context, principal Principal) ([]database.APIToken, error) {
	if principal.APITokenID != 0 {
		return nil, repository.ErrAccessDenied
	}

	return s.store.APITokens(ctx, principal.UserID, principal.CredentialVersion, s.now())
}

// RevokeAPIToken invalidates one of the caller's credentials immediately.
func (s *AuthService) RevokeAPIToken(ctx context.Context, principal Principal, id int64) error {
	if principal.APITokenID != 0 {
		return repository.ErrAccessDenied
	}

	return s.store.RevokeAPIToken(ctx, principal.UserID, id)
}

// AuthenticateAPIToken derives a principal from the token and freshly loaded user.
func (s *AuthService) AuthenticateAPIToken(ctx context.Context, raw, peer string) (Principal, error) {
	if !strings.HasPrefix(raw, "cf_") || !validAuthToken(strings.TrimPrefix(raw, "cf_")) {
		return Principal{}, ErrAuthentication
	}

	token, err := s.store.APIToken(ctx, tokenHash(raw), s.now(), peer)
	if err != nil {
		return Principal{}, err
	}

	principal := PrincipalFromSession(database.UserSession{UserID: token.UserID, User: token.User})
	principal.APITokenID, principal.TokenScopes = token.ID, token.Scopes

	return s.Access().EffectivePrincipal(ctx, principal)
}
