package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/utils"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// OIDCConfig configures a single optional OpenID Connect provider.
type OIDCConfig struct {
	Issuer        string
	ClientID      string
	ClientSecret  string
	PublicURL     string
	DisableLocal  bool
	AutoLinkEmail bool
}

const oidcFlowLifetime = 5 * time.Minute

// ErrOIDCRememberedAuthentication indicates that the provider did not prove a new sign-in.
var ErrOIDCRememberedAuthentication = errors.New("try signing in without Stay signed in on this device")

// OIDCStartOptions are bound to this single-use flow, never read from the callback.
type OIDCStartOptions struct {
	StaySignedIn bool `json:"stay_signed_in"`
	Inbox        bool `json:"inbox"`
}

type oidcAttempt struct {
	state, nonce, verifier string
	sessionHash            string
	expires                time.Time
	userID, version        int64
	options                OIDCStartOptions
}

// OIDCService owns provider validation and short-lived, single-use browser flows.
type OIDCService struct {
	auth     *AuthService
	issuer   string
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	provider *oidc.Provider
	userInfo bool
	client   *http.Client
	mu       sync.Mutex
	attempts map[string]oidcAttempt
}

// NewOIDCService discovers the configured provider and checks that login remains possible.
func NewOIDCService(ctx context.Context, auth *AuthService, config OIDCConfig) (*OIDCService, error) {
	if config.Issuer == "" {
		if config.ClientID != "" || config.ClientSecret != "" || config.AutoLinkEmail {
			return nil, errors.New("OIDC issuer and client ID are required when configuring OIDC")
		}

		if auth.store != nil {
			if err := auth.store.PruneLoginProviders(ctx, "", false); err != nil {
				return nil, err
			}
		}

		auth.loginProvider = ""
		auth.autoLinkEmail = false
		auth.disableLocal = false

		return nil, nil
	}

	issuer, err := url.Parse(config.Issuer)
	if err != nil || !oidcURL(issuer) || issuer.RawQuery != "" || issuer.Fragment != "" || config.ClientID == "" {
		return nil, errors.New("OIDC requires a valid HTTPS issuer and client ID (HTTP is allowed on loopback)")
	}

	public, err := url.Parse(config.PublicURL)
	if err != nil || !oidcURL(public) || public.RawQuery != "" || public.Fragment != "" || public.Path != "" && public.Path != "/" {
		return nil, errors.New("OIDC requires an explicit public URL using HTTPS (HTTP is allowed on loopback)")
	}

	client := &http.Client{Timeout: 15 * time.Second}
	providerContext := oidc.ClientContext(ctx, client)

	provider, err := oidc.NewProvider(providerContext, config.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discover OIDC provider: %w", err)
	}

	endpoint := provider.Endpoint()

	var metadata struct {
		KeysURL     string `json:"jwks_uri"`
		UserInfoURL string `json:"userinfo_endpoint"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return nil, errors.New("invalid OIDC provider metadata")
	}

	for _, value := range []string{endpoint.AuthURL, endpoint.TokenURL, metadata.KeysURL} {
		parsed, err := url.Parse(value)
		if err != nil || !oidcURL(parsed) {
			return nil, errors.New("OIDC provider endpoints must use HTTPS (HTTP is allowed on loopback)")
		}
	}

	if metadata.UserInfoURL != "" {
		parsed, err := url.Parse(metadata.UserInfoURL)
		if err != nil || !oidcURL(parsed) {
			return nil, errors.New("OIDC UserInfo endpoint must use HTTPS (HTTP is allowed on loopback)")
		}
	}

	disableLocal := false

	if config.DisableLocal {
		ready, err := auth.store.HasOIDCAdmin(ctx, config.Issuer)
		if err != nil {
			return nil, err
		}

		disableLocal = ready
	}

	if err := auth.store.PruneLoginProviders(ctx, config.Issuer, disableLocal); err != nil {
		return nil, err
	}

	auth.loginProvider = config.Issuer
	auth.autoLinkEmail = config.AutoLinkEmail
	auth.disableLocal = config.DisableLocal

	return &OIDCService{auth: auth, issuer: config.Issuer, client: client, provider: provider, userInfo: metadata.UserInfoURL != "", attempts: make(map[string]oidcAttempt), verifier: provider.Verifier(&oidc.Config{ClientID: config.ClientID}), oauth: oauth2.Config{
		ClientID: config.ClientID, ClientSecret: config.ClientSecret, Endpoint: endpoint,
		RedirectURL: strings.TrimRight(config.PublicURL, "/") + "/api/v1/auth/oidc/callback",
		Scopes:      []string{oidc.ScopeOpenID, "profile", "email"},
	}}, nil
}

func oidcURL(value *url.URL) bool {
	return value != nil && value.Host != "" && value.User == nil && (value.Scheme == "https" || value.Scheme == "http" && (value.Hostname() == "localhost" || value.Hostname() == "127.0.0.1" || value.Hostname() == "::1"))
}

// Start creates a flow bound to a private browser cookie, with PKCE and nonce.
func (s *OIDCService) Start(ctx context.Context, linkToken string, options OIDCStartOptions) (string, string, error) {
	var session database.UserSession

	if linkToken != "" {
		var err error

		options = OIDCStartOptions{}

		session, err = s.auth.recentSession(ctx, linkToken)
		if err != nil {
			return "", "", err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.auth.now()
	for key, attempt := range s.attempts {
		if !attempt.expires.After(now) {
			delete(s.attempts, key)
		}
	}

	if len(s.attempts) >= 1000 {
		return "", "", ErrAuthRate
	}

	cookie := authToken()
	attempt := oidcAttempt{state: authToken(), nonce: authToken(), verifier: oauth2.GenerateVerifier(), expires: now.Add(oidcFlowLifetime), userID: session.UserID, version: session.CredentialVersion, sessionHash: session.Hash, options: options}
	s.attempts[tokenHash(cookie)] = attempt

	params := []oauth2.AuthCodeOption{oidc.Nonce(attempt.nonce), oauth2.S256ChallengeOption(attempt.verifier)}
	if options.StaySignedIn {
		params = append(params, oauth2.SetAuthURLParam("max_age", "0"))
	}

	return s.oauth.AuthCodeURL(attempt.state, params...), cookie, nil
}

// OIDCAutoLinkEnabled allows administrators to provision users without a local password.
func (s *AuthService) OIDCAutoLinkEnabled() bool { return s.autoLinkEmail }

// Linked reports whether an account is linked to this provider.
func (s *OIDCService) Linked(ctx context.Context, userID int64) (bool, error) {
	return s.auth.store.HasOIDCIdentity(ctx, userID, s.issuer)
}

// OIDCLogin contains the rotated login and the browser's original destination.
type OIDCLogin struct {
	database.UserSession
	Token string `json:"-"`
	Inbox bool
}

// Complete consumes a flow before exchanging its code and validating the signed ID token.
func (s *OIDCService) Complete(ctx context.Context, cookie, state, code string) (OIDCLogin, error) {
	key := tokenHash(cookie)

	s.mu.Lock()
	attempt, ok := s.attempts[key]
	delete(s.attempts, key)
	s.mu.Unlock()

	if !ok || !attempt.expires.After(s.auth.now()) || subtle.ConstantTimeCompare([]byte(attempt.state), []byte(state)) != 1 {
		return OIDCLogin{}, ErrAuthentication
	}

	// Only the bound browser and validated state may select a return route,
	// including when the user needs to retry with a standard login.
	login := OIDCLogin{Inbox: attempt.options.Inbox}
	if code == "" {
		if attempt.options.StaySignedIn {
			return login, ErrOIDCRememberedAuthentication
		}

		return login, ErrAuthentication
	}

	var err error

	login.UserSession, login.Token, err = s.exchange(ctx, attempt, code)

	return login, err
}

func (s *OIDCService) exchange(ctx context.Context, attempt oidcAttempt, code string) (database.UserSession, string, error) {
	ctx = oidc.ClientContext(ctx, s.client)

	token, err := s.oauth.Exchange(ctx, code, oauth2.VerifierOption(attempt.verifier))
	if err != nil {
		return database.UserSession{}, "", ErrAuthentication
	}

	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return database.UserSession{}, "", ErrAuthentication
	}

	id, err := s.verifier.Verify(ctx, raw)
	if err != nil || id.Subject == "" || len(id.Subject) > 255 || subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(attempt.nonce)) != 1 {
		return database.UserSession{}, "", ErrAuthentication
	}

	if attempt.options.StaySignedIn {
		// max_age=0 requires active reauthentication and a signed auth_time.
		// Token issuance time alone can come from a much older SSO login.
		var proof struct {
			AuthTime int64 `json:"auth_time"`
		}

		const skew = time.Minute
		if err := id.Claims(&proof); err != nil || proof.AuthTime < attempt.expires.Add(-oidcFlowLifetime-skew).Unix() || proof.AuthTime > s.auth.now().Add(skew).Unix() {
			return database.UserSession{}, "", ErrOIDCRememberedAuthentication
		}
	}

	var claims struct {
		AuthorizedParty string `json:"azp"`
		Username        string `json:"preferred_username"`
		Name            string `json:"name"`
		Email           string `json:"email"`
		EmailVerified   bool   `json:"email_verified"`
		Picture         string `json:"picture"`
	}
	if err := id.Claims(&claims); err != nil || claims.AuthorizedParty != "" && claims.AuthorizedParty != s.oauth.ClientID || len(id.Audience) > 1 && claims.AuthorizedParty != s.oauth.ClientID {
		return database.UserSession{}, "", ErrAuthentication
	}

	if s.userInfo {
		info, err := s.provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
		if err != nil || info.Subject != id.Subject {
			return database.UserSession{}, "", ErrAuthentication
		}

		var profile struct {
			Name          string `json:"name"`
			Email         string `json:"email"`
			EmailVerified *bool  `json:"email_verified"`
			Picture       string `json:"picture"`
		}
		if err := info.Claims(&profile); err != nil {
			return database.UserSession{}, "", ErrAuthentication
		}

		if profile.Name != "" {
			claims.Name = profile.Name
		}

		if profile.Email != "" {
			// Verification applies only to the email asserted alongside it.
			if utils.NormalizeEmail(profile.Email) != utils.NormalizeEmail(claims.Email) {
				claims.EmailVerified = false
			}

			if profile.EmailVerified != nil {
				claims.EmailVerified = *profile.EmailVerified
			}

			claims.Email = profile.Email
		}

		if profile.Picture != "" {
			claims.Picture = profile.Picture
		}
	}

	name := strings.Map(func(r rune) rune {
		if utils.IsValidIdentifierCharacter(r) {
			return r
		}

		return -1
	}, strings.ToLower(claims.Username))
	if len(name) > limits.UsernameMax {
		name = name[:limits.UsernameMax]
	}

	name = strings.Trim(name, "._-")
	if name == "" {
		name = "oidc"
	} else if len(name) < limits.UsernameMin {
		name += "-oidc"
	}

	displayName := strings.TrimSpace(claims.Name)
	if !validDisplayName(displayName) {
		displayName = ""
	}

	email := utils.NormalizeEmail(claims.Email)
	if !validEmail(email) {
		email = ""
	}

	picture := ""
	if parsed, err := url.Parse(claims.Picture); err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && len(claims.Picture) <= 2048 {
		picture = claims.Picture
	}

	input := repository.OIDCAccountInput{
		Issuer: s.issuer, Subject: id.Subject, Username: name,
		LinkUserID: attempt.userID, CredentialVersion: attempt.version, LinkSessionHash: attempt.sessionHash,
		Name: displayName, Email: email, Picture: picture,
		Options: repository.OIDCAccountOptions{AutoLinkEmail: s.auth.autoLinkEmail, EmailVerified: claims.EmailVerified, DisableLocal: s.auth.disableLocal},
	}
	session, rawSession := newUserSession(0, 0, s.auth.now(), attempt.options.StaySignedIn)
	session.UserAgent = sessionUserAgent(ctx)

	session, err = s.auth.store.CreateOIDCSession(ctx, input, session, s.auth.now)
	if err != nil {
		return database.UserSession{}, "", err
	}

	return session, rawSession, nil
}
