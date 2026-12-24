package service

import (
	"context"
	"crypto/subtle"
	"errors"
	"sync"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
)

const browserFlowLifetime = 5 * time.Minute

// ErrRememberedAuthentication indicates the provider did not prove fresh sign-in.
var ErrRememberedAuthentication = errors.New("try signing in without Stay signed in on this device")

// A protocol supplies a redirect and a one-use verifier. It never receives a
// Campfire session, chooses a local account, or sets account policy.
type beginLogin func(state string, remember bool) (string, verifyLogin)
type verifyLogin func(ctx context.Context, code string) (verifiedIdentity, error)

type verifiedIdentity struct {
	subject         string
	authenticatedAt int64
	profile         func() (loginProfile, error)
}

type loginProfile struct {
	username, name, email, picture string
	emailVerified                  bool
}

// LoginStartOptions captures the browser's persistence and return-route choices.
type LoginStartOptions struct {
	StaySignedIn bool `json:"stay_signed_in"`
	Inbox        bool `json:"inbox"`
}

type browserAttempt struct {
	state, sessionHash string
	expires            time.Time
	userID, version    int64
	options            LoginStartOptions
	verify             verifyLogin
}

// Each registration has independent pending flows. Replacing it invalidates
// all outstanding attempts, even when the issuer origin hasn't changed.
type browserLogin struct {
	auth      *AuthService
	authority repository.LoginAuthority
	begin     beginLogin
	mu        sync.Mutex
	attempts  map[string]browserAttempt
}

func (s *AuthService) bindLogin(authority repository.LoginAuthority, begin beginLogin) *browserLogin {
	return &browserLogin{auth: s, authority: authority, begin: begin, attempts: make(map[string]browserAttempt)}
}

// Start creates a flow bound to a private browser cookie, with server-owned policy.
func (s *browserLogin) Start(ctx context.Context, linkToken string, options LoginStartOptions) (string, string, error) {
	var session database.UserSession

	if linkToken != "" {
		var err error

		options = LoginStartOptions{}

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
	state := authToken()
	target, verify := s.begin(state, options.StaySignedIn)
	s.attempts[tokenHash(cookie)] = browserAttempt{state: state, verify: verify, expires: now.Add(browserFlowLifetime), userID: session.UserID, version: session.CredentialVersion, sessionHash: session.Hash, options: options}

	return target, cookie, nil
}

// BrowserLoginResult contains the rotated login and the browser's original destination.
type BrowserLoginResult struct {
	database.UserSession
	Token string `json:"-"`
	Inbox bool
}

// Complete consumes a flow before asking the provider to verify the identity.
func (s *browserLogin) Complete(ctx context.Context, cookie, state, code string) (BrowserLoginResult, error) {
	key := tokenHash(cookie)

	s.mu.Lock()
	attempt, ok := s.attempts[key]
	delete(s.attempts, key)
	s.mu.Unlock()

	if !ok || !attempt.expires.After(s.auth.now()) || subtle.ConstantTimeCompare([]byte(attempt.state), []byte(state)) != 1 {
		return BrowserLoginResult{}, ErrAuthentication
	}

	// Only the bound browser and validated state may select a return route,
	// including when the user needs to retry with a standard login.
	login := BrowserLoginResult{Inbox: attempt.options.Inbox}
	if code == "" {
		if attempt.options.StaySignedIn {
			return login, ErrRememberedAuthentication
		}

		return login, ErrAuthentication
	}

	identity, err := attempt.verify(ctx, code)
	if err != nil {
		return login, err
	}

	if identity.subject == "" {
		return login, ErrAuthentication
	}

	if attempt.options.StaySignedIn {
		// Token issuance alone is not fresh authentication.
		const skew = time.Minute
		if identity.authenticatedAt < attempt.expires.Add(-browserFlowLifetime-skew).Unix() || identity.authenticatedAt > s.auth.now().Add(skew).Unix() {
			return login, ErrRememberedAuthentication
		}
	}
	// Don't request profile data until the proof satisfies the browser policy.
	var profile loginProfile
	if identity.profile != nil {
		profile, err = identity.profile()
		if err != nil {
			return login, err
		}
	}

	input := repository.IdentityInput{
		Subject: identity.subject, Username: profile.username, Name: profile.name, Email: profile.email, Picture: profile.picture,
		EmailVerified: profile.emailVerified,
		LinkUserID:    attempt.userID, CredentialVersion: attempt.version, LinkSessionHash: attempt.sessionHash,
	}
	login.UserSession, login.Token, err = s.auth.issueSession(ctx, attempt.options.StaySignedIn, func(session database.UserSession, _ time.Time) (database.UserSession, error) {
		return s.auth.store.CreateIdentitySession(ctx, s.authority, input, session, s.auth.now)
	})

	return login, err
}
