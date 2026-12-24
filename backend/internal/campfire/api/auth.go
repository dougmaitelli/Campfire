package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/buildinfo"
)

const sessionCookie = "campfire_session"

type authState struct {
	Version       string `json:"version,omitempty"`
	Authenticated bool   `json:"authenticated"`
	SetupRequired bool   `json:"setup_required"`
	*service.Principal
	CSRFToken      string                `json:"csrf_token,omitempty"`
	ExpiresAt      int64                 `json:"expires_at,omitempty"`
	LocalLogin     bool                  `json:"local_login"`
	LoginProviders []service.LoginOption `json:"login_providers,omitempty"`
	ViewAs         *viewAsState          `json:"view_as,omitempty"`
	ViewAsEnded    bool                  `json:"view_as_ended,omitempty"`
}

type principalKey struct{}
type ownerSessionKey struct{}

// ownerSession is for immediate browser-only account reads. Mutations and
// long-running responses must recheck the session at the point of use.
func ownerSession(r *http.Request) (database.UserSession, error) {
	session, ok := r.Context().Value(ownerSessionKey{}).(database.UserSession)
	if !ok || session.UserID != currentUser(r).UserID {
		return database.UserSession{}, service.ErrAuthentication
	}

	return session, nil
}

func currentUser(r *http.Request) service.Principal {
	principal, _ := r.Context().Value(principalKey{}).(service.Principal)
	return principal
}

func sessionState(session database.UserSession) authState {
	principal := service.PrincipalFromSession(session)
	return authState{Version: buildinfo.Version, Authenticated: true, Principal: &principal, CSRFToken: session.CSRF, ExpiresAt: session.ExpiresAt}
}

func browserToken(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}

	return cookie.Value
}

func (a *API) tokenPrincipal(r *http.Request) (service.Principal, error) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return service.Principal{}, service.ErrAuthentication
	}

	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return service.Principal{}, service.ErrAuthentication
	}

	return a.auth.AuthenticateAPIToken(r.Context(), parts[1], r.RemoteAddr)
}

// requestPrincipal is also used by long-running responses to recheck revocation.
func (a *API) requestPrincipal(r *http.Request) (service.Principal, error) {
	if _, exists := r.Header["Authorization"]; exists {
		return a.tokenPrincipal(r)
	}

	session, _, err := a.auth.Session(r.Context(), browserToken(r))
	if err != nil {
		return service.Principal{}, err
	}

	principal, _, err := a.browserPrincipal(r, session)

	return principal, err
}

func (a *API) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires int64) {
	cookie := &http.Cookie{Name: sessionCookie, Value: token, Path: "/api", HttpOnly: true, Secure: r.TLS != nil || a.origin.HTTPSHost != "", SameSite: http.SameSiteStrictMode, MaxAge: int(expires - time.Now().Unix()), Expires: time.Unix(expires, 0)}
	if token == "" || cookie.MaxAge <= 0 {
		cookie.MaxAge = -1
		cookie.Expires = time.Unix(1, 0)
	}

	http.SetCookie(w, cookie)
}

type authPolicy int

const (
	browserOrToken authPolicy = iota
	tokenOnly
)

func withPrincipal(r *http.Request, principal service.Principal) *http.Request {
	ctx := service.WithActor(r.Context(), principal)
	return r.WithContext(context.WithValue(ctx, principalKey{}, principal))
}

// Apply token restrictions to the actual API operation, including operations
// dispatched in-process after authentication by another transport.
func restrictTokenRoutes(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal := currentUser(r)
		if principal.APITokenID != 0 {
			auditActor(r, principal)

			if strings.HasPrefix(r.URL.Path, "/api/v1/auth/") || r.URL.Path == "/api/v1/tokens" || strings.HasPrefix(r.URL.Path, "/api/v1/tokens/") {
				writeError(w, repository.ErrAccessDenied)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

// Only these two operations with one unescaped ID segment are public. Linking
// always goes through the browser session, CSRF and preview checks below.
func publicPluginLogin(r *http.Request) bool {
	path, ok := strings.CutPrefix(r.URL.Path, "/api/v1/auth/plugins/")
	if !ok || r.URL.EscapedPath() != r.URL.Path {
		return false
	}

	id, operation, ok := strings.Cut(path, "/")

	return ok && id != "" && (r.Method == http.MethodPost && operation == "start" || r.Method == http.MethodGet && operation == "callback")
}

func (a *API) authenticate(policy authPolicy, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")

		if a.auth == nil {
			writeMessage(w, http.StatusServiceUnavailable, adminNotConfigured, nil)
			return
		}

		unsafe := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		if unsafe {
			expected := a.origin.URL
			if expected == "" {
				scheme := "http"
				if r.TLS != nil {
					scheme = "https"
				}

				expected = scheme + "://" + r.Host
			}

			origin := r.Header.Get("Origin")
			if len(r.Header.Values("Origin")) > 1 || origin != "" && origin != expected || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				writeMessage(w, http.StatusForbidden, crossOrigin, nil)
				return
			}
		}

		if _, exists := r.Header["Authorization"]; exists || policy == tokenOnly {
			principal, err := a.tokenPrincipal(r)
			if err != nil {
				if errors.Is(err, service.ErrAuthentication) {
					w.Header().Set("WWW-Authenticate", "Bearer")
				}

				writeAuthError(w, err)

				return
			}

			accountLanguage(w, principal.Language)
			next.ServeHTTP(w, withPrincipal(r, principal))

			return
		}

		public := (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			(r.URL.Path == "/api/v1/auth/session" || r.URL.Path == "/api/v1/auth/oidc/start" || r.URL.Path == "/api/v1/auth/oidc/callback") ||
			r.Method == http.MethodPost && (r.URL.Path == "/api/v1/auth/login" || r.URL.Path == "/api/v1/auth/setup" || r.URL.Path == "/api/v1/auth/oidc/start")
		if public || publicPluginLogin(r) {
			next.ServeHTTP(w, r)
			return
		}

		session, _, err := a.auth.Session(r.Context(), browserToken(r))
		if err != nil {
			writeAuthError(w, err)
			return
		}

		accountLanguage(w, session.User.Language)

		if unsafe && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(session.CSRF)) != 1 {
			auditActor(r, service.PrincipalFromSession(session))
			writeMessage(w, http.StatusForbidden, csrf, nil)

			return
		}

		actor := service.PrincipalFromSession(session)
		auditActor(r, actor)

		principal := actor

		if r.URL.Path != "/api/v1/auth/view-as" && r.URL.Path != "/api/v1/auth/logout" {
			var preview *viewAsState

			principal, preview, err = a.browserPrincipal(r, session)
			if err == nil && preview != nil && !previewRequest(r) {
				auditTarget(r, fmt.Sprintf("user:%d reason:view_as_read_only", principal.UserID))
				writeMessage(w, http.StatusForbidden, previewReadOnly, nil)

				return
			}
		}

		if err != nil {
			writeError(w, err)
			return
		}

		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(r.URL.Path, "/api/v1/auth/") && principal.UserID == session.UserID {
			r = r.WithContext(context.WithValue(r.Context(), ownerSessionKey{}, session))
		}

		next.ServeHTTP(w, withPrincipal(r, principal))
	})
}

func writeAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, repository.ErrMFARequired):
		writeMessage(w, http.StatusUnauthorized, knownErrors[repository.ErrMFARequired], map[string]any{"two_factor_required": true})
	case errors.Is(err, service.ErrMFACode):
		writeMessage(w, http.StatusUnauthorized, knownErrors[service.ErrMFACode], nil)
	case errors.Is(err, repository.ErrRecentAuthenticationRequired):
		writeMessage(w, http.StatusForbidden, localizedError("auth.recent_authentication_required"), nil)
	case errors.Is(err, service.ErrAuthentication):
		writeMessage(w, http.StatusUnauthorized, credentials, nil)
	case errors.Is(err, service.ErrAdminExists):
		writeMessage(w, http.StatusConflict, knownErrors[service.ErrAdminExists], nil)
	case errors.Is(err, repository.ErrEmailRequired):
		writeMessage(w, http.StatusBadRequest, knownErrors[repository.ErrEmailRequired], nil)
	case errors.Is(err, service.ErrAuthInput):
		writeMessage(w, http.StatusBadRequest, knownErrors[service.ErrAuthInput], nil)
	case errors.Is(err, service.ErrAuthRate):
		w.Header().Set("Retry-After", "60")
		writeMessage(w, http.StatusTooManyRequests, knownErrors[service.ErrAuthRate], nil)
	default:
		writeError(w, err)
	}
}

func (a *API) authSession(w http.ResponseWriter, r *http.Request) {
	session, _, err := a.auth.Session(r.Context(), browserToken(r))
	if err == nil {
		a.writeLoginState(w, r, session)
		return
	}

	if !errors.Is(err, service.ErrAuthentication) {
		writeAuthError(w, err)
		return
	}

	setup, err := a.auth.NeedsSetup(r.Context())
	if err != nil {
		writeAuthError(w, err)
		return
	}

	localLogin, err := a.auth.LocalLoginEnabled(r.Context())
	if err != nil {
		writeAuthError(w, err)
		return
	}

	a.writeAuthState(w, r, authState{SetupRequired: setup, LocalLogin: localLogin})
}

func (a *API) writeLoginState(w http.ResponseWriter, r *http.Request, session database.UserSession) {
	state := sessionState(session)

	principal, preview, err := a.browserPrincipal(r, session)
	if previewUnavailable(err) {
		a.setViewAsCookie(w, r, session, 0)

		state.ViewAsEnded = true
		principal, err = a.access.EffectivePrincipal(r.Context(), service.PrincipalFromSession(session))
	}

	if err != nil {
		writeError(w, err)
		return
	}

	state.Principal = &principal
	state.ViewAs = preview

	state.LocalLogin, err = a.auth.LocalLoginEnabled(r.Context())
	if err != nil {
		writeAuthError(w, err)
		return
	}

	a.writeAuthState(w, r, state)
}

func (a *API) writeAuthState(w http.ResponseWriter, r *http.Request, state authState) {
	var userID int64
	if state.Principal != nil {
		userID = state.UserID
	}

	includeAdditional := !state.SetupRequired && state.ViewAs == nil && r.URL.Path != "/api/v1/auth/setup"

	options, err := a.auth.LoginChoices(r.Context(), userID, includeAdditional)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	state.LoginProviders = options
	writeJSON(w, http.StatusOK, state)
}

func (a *API) authAttempt(w http.ResponseWriter, r *http.Request, setup bool) {
	localLogin, err := a.auth.LocalLoginEnabled(r.Context())
	if err != nil {
		writeAuthError(w, err)
		return
	}

	if !localLogin {
		writeMessage(w, http.StatusForbidden, localLoginDisabled, nil)
		return
	}

	address, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		address = r.RemoteAddr
	}

	if !a.auth.AllowAttempt(address) {
		writeAuthError(w, service.ErrAuthRate)
		return
	}

	var input struct {
		Username     string `json:"username"`
		Password     string `json:"password"`
		SetupToken   string `json:"setup_token,omitempty"`
		Email        string `json:"email,omitempty"`
		Code         string `json:"code,omitempty"`
		StaySignedIn bool   `json:"stay_signed_in,omitempty"`
	}
	if !decodeRequest(w, r, &input, 8192) {
		return
	}

	var session database.UserSession

	var token string

	ctx := service.WithSessionUserAgent(r.Context(), r.UserAgent())
	if setup {
		session, token, err = a.auth.Setup(ctx, input.SetupToken, input.Username, input.Password, input.Email)
	} else {
		session, token, err = a.auth.Login(ctx, input.Username, input.Password, browserToken(r), service.LoginOptions{Code: input.Code, StaySignedIn: input.StaySignedIn})
	}

	if err != nil {
		writeAuthError(w, err)
		return
	}

	session, _, err = a.auth.Session(r.Context(), token)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	a.setSessionCookie(w, r, token, session.ExpiresAt)
	auditActor(r, service.PrincipalFromSession(session))
	a.writeLoginState(w, r, session)
}

func (a *API) authSetup(w http.ResponseWriter, r *http.Request) { a.authAttempt(w, r, true) }
func (a *API) authLogin(w http.ResponseWriter, r *http.Request) { a.authAttempt(w, r, false) }

func (a *API) authLogout(w http.ResponseWriter, r *http.Request) {
	if err := a.auth.Logout(r.Context(), browserToken(r)); err != nil {
		writeAuthError(w, err)
		return
	}

	a.setSessionCookie(w, r, "", 0)
	w.WriteHeader(http.StatusNoContent)
}
