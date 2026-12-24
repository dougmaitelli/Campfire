package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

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

// oidcSettings is supplied by the trusted registration, not the issuer.
type oidcSettings struct {
	callback      string
	client        *http.Client
	allowEndpoint func(string) bool
	loadSecret    func() (string, error)
	profile       bool
	publicClient  bool
}

type oidcProvider struct {
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	provider *oidc.Provider
	userInfo bool
	settings oidcSettings
}

// Validate checks local settings without contacting the identity provider.
func (config OIDCConfig) Validate() error {
	if config.Issuer == "" {
		if config.ClientID != "" || config.ClientSecret != "" || config.AutoLinkEmail {
			return errors.New("OIDC issuer and client ID are required when configuring OIDC")
		}

		return nil
	}

	issuer, err := url.Parse(config.Issuer)
	if err != nil || !oidcURL(issuer) || issuer.RawQuery != "" || issuer.Fragment != "" || config.ClientID == "" {
		return errors.New("OIDC requires a valid HTTPS issuer and client ID (HTTP is allowed on loopback)")
	}

	if !validLoginOrigin(config.PublicURL) {
		return errors.New("OIDC requires an explicit public URL using HTTPS (HTTP is allowed on loopback)")
	}

	return nil
}

func validLoginOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && oidcURL(u) && !strings.ContainsAny(raw, "?#") && (u.EscapedPath() == "" || u.EscapedPath() == "/")
}

func discoverOIDC(ctx context.Context, config OIDCConfig, settings oidcSettings) (beginLogin, error) {
	if err := config.Validate(); err != nil || config.Issuer == "" {
		return nil, err
	}

	providerContext := oidc.ClientContext(ctx, settings.client)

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
		if settings.allowEndpoint != nil && !settings.allowEndpoint(value) {
			return nil, ErrAuthentication
		}

		if err != nil || !oidcURL(parsed) {
			return nil, errors.New("OIDC provider endpoints must use HTTPS (HTTP is allowed on loopback)")
		}
	}

	if settings.profile && metadata.UserInfoURL != "" {
		parsed, err := url.Parse(metadata.UserInfoURL)
		if err != nil || !oidcURL(parsed) {
			return nil, errors.New("OIDC UserInfo endpoint must use HTTPS (HTTP is allowed on loopback)")
		}
	}

	scopes := []string{oidc.ScopeOpenID}
	if settings.profile {
		scopes = append(scopes, "profile", "email")
	}

	if settings.publicClient {
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	}

	p := &oidcProvider{
		settings: settings, provider: provider, userInfo: settings.profile && metadata.UserInfoURL != "",
		verifier: provider.Verifier(&oidc.Config{ClientID: config.ClientID}),
		oauth:    oauth2.Config{ClientID: config.ClientID, ClientSecret: config.ClientSecret, Endpoint: endpoint, RedirectURL: strings.TrimRight(config.PublicURL, "/") + settings.callback, Scopes: scopes},
	}

	return p.begin, nil
}

func oidcURL(value *url.URL) bool {
	return value != nil && value.Host != "" && value.User == nil && (value.Scheme == "https" || value.Scheme == "http" && (value.Hostname() == "localhost" || value.Hostname() == "127.0.0.1" || value.Hostname() == "::1"))
}

func (s *oidcProvider) begin(state string, remember bool) (string, verifyLogin) {
	nonce, verifier := authToken(), oauth2.GenerateVerifier()

	params := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if remember {
		params = append(params, oauth2.SetAuthURLParam("max_age", "0"))
	}

	return s.oauth.AuthCodeURL(state, params...), func(ctx context.Context, code string) (verifiedIdentity, error) {
		return s.exchange(ctx, code, nonce, verifier, remember)
	}
}

func (s *oidcProvider) exchange(ctx context.Context, code, nonce, verifier string, remember bool) (verifiedIdentity, error) {
	ctx = oidc.ClientContext(ctx, s.settings.client)
	client := &s.oauth
	// Resolve protected secrets only after the one-use browser flow is consumed.
	if s.settings.loadSecret != nil {
		secret, err := s.settings.loadSecret()
		if err != nil || secret == "" {
			return verifiedIdentity{}, ErrAuthentication
		}

		client = &oauth2.Config{ClientID: s.oauth.ClientID, ClientSecret: secret, RedirectURL: s.oauth.RedirectURL, Endpoint: s.oauth.Endpoint, Scopes: s.oauth.Scopes}
	}

	token, err := client.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return verifiedIdentity{}, ErrAuthentication
	}

	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return verifiedIdentity{}, ErrAuthentication
	}

	id, err := s.verifier.Verify(ctx, raw)
	if err != nil || id.Subject == "" || len(id.Subject) > 255 || subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(nonce)) != 1 {
		return verifiedIdentity{}, ErrAuthentication
	}

	identity := verifiedIdentity{subject: id.Subject}

	if remember {
		var proof struct {
			AuthTime int64 `json:"auth_time"`
		}
		if err := id.Claims(&proof); err != nil {
			return verifiedIdentity{}, ErrRememberedAuthentication
		}

		identity.authenticatedAt = proof.AuthTime
	}

	var claims oidcClaims
	if err := id.Claims(&claims); err != nil || claims.AuthorizedParty != "" && claims.AuthorizedParty != s.oauth.ClientID || len(id.Audience) > 1 && claims.AuthorizedParty != s.oauth.ClientID {
		return verifiedIdentity{}, ErrAuthentication
	}

	if s.settings.profile {
		identity.profile = func() (loginProfile, error) {
			return s.profile(ctx, token, id.Subject, claims)
		}
	}

	return identity, nil
}

type oidcClaims struct {
	AuthorizedParty string `json:"azp"`
	Username        string `json:"preferred_username"`
	Name            string `json:"name"`
	Email           string `json:"email"`
	EmailVerified   bool   `json:"email_verified"`
	Picture         string `json:"picture"`
}

func (s *oidcProvider) profile(ctx context.Context, token *oauth2.Token, subject string, claims oidcClaims) (loginProfile, error) {
	if s.userInfo {
		info, err := s.provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
		if err != nil || info.Subject != subject {
			return loginProfile{}, ErrAuthentication
		}

		var profile struct {
			Name          string `json:"name"`
			Email         string `json:"email"`
			EmailVerified *bool  `json:"email_verified"`
			Picture       string `json:"picture"`
		}
		if err := info.Claims(&profile); err != nil {
			return loginProfile{}, ErrAuthentication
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

	return loginProfile{username: name, name: displayName, email: email, picture: picture, emailVerified: claims.EmailVerified}, nil
}
