package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
)

const oidcCookie = "campfire_oidc"

func (a *API) oidcFlowCookie(w http.ResponseWriter, r *http.Request, value string) {
	cookie := &http.Cookie{Name: oidcCookie, Value: value, Path: "/api/v1/auth/oidc", HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(a.origin, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: 300}
	if value == "" {
		cookie.MaxAge = -1
	}

	http.SetCookie(w, cookie)
}

func (a *API) startOIDC(w http.ResponseWriter, r *http.Request, link bool) {
	if a.oidc == nil {
		writeMessage(w, http.StatusNotFound, oidcDisabled, nil)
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

	var options service.OIDCStartOptions

	var linkToken string

	switch {
	case link:
		linkToken = browserToken(r)
	case r.Method == http.MethodPost:
		// authenticate checks the origin against the panel. Require it here:
		// a navigable URL must never opt a browser into a remembered login.
		if r.Header.Get("Origin") == "" {
			writeMessage(w, http.StatusForbidden, crossOrigin, nil)
			return
		}

		if !decodeRequest(w, r, &options, 1024) {
			return
		}
	default:
		options.Inbox = r.URL.Query().Get("inbox") == "true"
	}

	target, cookie, err := a.oidc.Start(r.Context(), linkToken, options)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	a.oidcFlowCookie(w, r, cookie)

	if r.Method == http.MethodPost {
		writeJSON(w, http.StatusOK, map[string]string{"url": target})
		return
	}

	http.Redirect(w, r, target, http.StatusFound)
}

func (a *API) oidcStart(w http.ResponseWriter, r *http.Request) {
	a.startOIDC(w, r, false)
}

func (a *API) oidcLink(w http.ResponseWriter, r *http.Request) {
	a.startOIDC(w, r, true)
}

func (a *API) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if a.oidc == nil {
		writeMessage(w, http.StatusNotFound, oidcDisabled, nil)
		return
	}

	cookie, err := r.Cookie(oidcCookie)
	a.oidcFlowCookie(w, r, "")

	if err != nil {
		if event := requestAuditEvent(r); event != nil {
			event.Outcome = audit.Failed
		}

		http.Redirect(w, r, "/?oidc_error=1", http.StatusSeeOther)

		return
	}

	ctx := service.WithSessionUserAgent(r.Context(), r.UserAgent())

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	login, err := a.oidc.Complete(ctx, cookie.Value, r.URL.Query().Get("state"), r.URL.Query().Get("code"))
	if err != nil {
		if event := requestAuditEvent(r); event != nil {
			event.Outcome = audit.Failed
		}

		target := "/?oidc_error=1"

		switch {
		case errors.Is(err, repository.ErrEmailRequired):
			target = "/?oidc_error=email_required"
		case errors.Is(err, repository.ErrRecentAuthenticationRequired):
			target = "/?oidc_error=recent_authentication_required"
		case errors.Is(err, service.ErrOIDCRememberedAuthentication):
			target = "/?oidc_error=remembered_authentication_unavailable"
		}

		if login.Inbox {
			target += "#notifications"
		}

		http.Redirect(w, r, target, http.StatusSeeOther)

		return
	}

	a.setSessionCookie(w, r, login.Token, login.ExpiresAt)
	auditActor(r, service.PrincipalFromSession(login.UserSession))

	target := "/"
	if login.Inbox {
		target = "/#notifications"
	}

	http.Redirect(w, r, target, http.StatusSeeOther)
}
