package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
)

func (a *API) providerFlowCookie(r *http.Request, value string) *http.Cookie {
	cookie := &http.Cookie{Name: "campfire_oidc", Value: value, Path: "/api/v1/auth/oidc", HttpOnly: true, Secure: r.TLS != nil || a.origin.HTTPSHost != "", SameSite: http.SameSiteLaxMode, MaxAge: 300}
	if id := r.PathValue("id"); id != "" {
		cookie.Name, cookie.Path = "campfire_plugin_login", plugins.LoginCallbackPath(id)
	}

	if value == "" {
		cookie.MaxAge = -1
	}

	return cookie
}

func (a *API) startProviderLogin(w http.ResponseWriter, r *http.Request, link bool) {
	id := r.PathValue("id")
	if id == "" && !a.auth.NativeLoginEnabled() {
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

	type providerSelection struct {
		Revision string `json:"revision"`
	}

	var input struct {
		providerSelection
		service.LoginStartOptions
	}

	var linkToken string

	switch {
	case link:
		linkToken = browserToken(r)
		if linkToken == "" {
			writeAuthError(w, service.ErrAuthentication)
			return
		}

		if id != "" && !decodeRequest(w, r, &input.providerSelection, 1024) {
			return
		}
	case r.Method == http.MethodPost:
		// authenticate checks the origin against the panel. Require it here:
		// a navigable URL must never opt a browser into a remembered login.
		if r.Header.Get("Origin") == "" {
			writeMessage(w, http.StatusForbidden, crossOrigin, nil)
			return
		}

		var body any = &input.LoginStartOptions
		if id != "" {
			body = &input
		}

		if !decodeRequest(w, r, body, 1024) {
			return
		}
	default:
		input.Inbox = r.URL.Query().Get("inbox") == "true"
	}

	target, cookie, err := a.auth.StartLogin(r.Context(), id, input.Revision, linkToken, input.LoginStartOptions)
	if err != nil {
		writeAuthError(w, err)
		return
	}

	http.SetCookie(w, a.providerFlowCookie(r, cookie))

	if r.Method == http.MethodPost {
		writeJSON(w, http.StatusOK, map[string]string{"url": target})
		return
	}

	http.Redirect(w, r, target, http.StatusFound)
}

func (a *API) providerStart(w http.ResponseWriter, r *http.Request) {
	a.startProviderLogin(w, r, false)
}

func (a *API) providerLink(w http.ResponseWriter, r *http.Request) {
	a.startProviderLogin(w, r, true)
}

func (a *API) providerCallback(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" && !a.auth.NativeLoginEnabled() {
		writeMessage(w, http.StatusNotFound, oidcDisabled, nil)
		return
	}

	flow := a.providerFlowCookie(r, "")
	if flow.Path != "" {
		http.SetCookie(w, flow)
	}

	login, err := a.completeProviderLogin(r, id, flow.Name)
	if err != nil {
		if event := requestAuditEvent(r); event != nil {
			event.Outcome = audit.Failed
		}

		prefix := "/?oidc_error="
		if id != "" {
			prefix = "/?provider_error="
		}

		target := prefix + "1"

		switch {
		case errors.Is(err, repository.ErrEmailRequired):
			target = prefix + "email_required"
		case errors.Is(err, repository.ErrRecentAuthenticationRequired):
			target = prefix + "recent_authentication_required"
		case errors.Is(err, service.ErrRememberedAuthentication):
			target = prefix + "remembered_authentication_unavailable"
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

func (a *API) completeProviderLogin(r *http.Request, id, cookieName string) (service.BrowserLoginResult, error) {
	cookie, err := r.Cookie(cookieName)
	if err != nil || cookie.Value == "" {
		return service.BrowserLoginResult{}, service.ErrAuthentication
	}

	ctx := service.WithSessionUserAgent(r.Context(), r.UserAgent())

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	query := r.URL.Query()

	return a.auth.CompleteLogin(ctx, id, cookie.Value, query.Get("state"), query.Get("code"))
}
