package service_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/panelorigin"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"
)

func TestOIDCBrowserBindsSessionPolicyAndInboxToStart(t *testing.T) {
	auth, oidc, authorize := service.OIDCBrowserFixture(t)

	origin, err := panelorigin.Parse("127.0.0.1:8080", "https://panel.example")
	if err != nil {
		t.Fatal(err)
	}

	handler := api.New(nil, nil, nil).WithAuthentication(auth, origin).WithOIDC(oidc).Handler()

	const (
		unavailable = "/?oidc_error=remembered_authentication_unavailable"
		remember    = `{"stay_signed_in":true}`
		inbox       = `{"stay_signed_in":true,"inbox":true}`
	)

	for _, test := range []struct {
		name, query, body, callback, wantLocation string
		remember, failure                         bool
		authTime                                  *int64
	}{
		{name: "standard ignores callback choices", callback: "stay_signed_in=true&inbox=true&redirect_uri=https://example.org", wantLocation: "/"},
		{name: "bookmarked link cannot request persistence", query: "?stay_signed_in=true&inbox=true", wantLocation: "/#notifications"},
		{name: "POST ignores query choices", query: "?stay_signed_in=true&inbox=true", body: "{}", wantLocation: "/"},
		{name: "remembered inbox", body: inbox, callback: "inbox=false&stay_signed_in=false", wantLocation: "/#notifications", remember: true, authTime: new(time.Now().Unix())},
		{name: "missing provider proof preserves inbox for retry", body: inbox, wantLocation: unavailable + "#notifications", remember: true, failure: true},
		{name: "stale provider proof", body: remember, callback: "inbox=true", wantLocation: unavailable, remember: true, failure: true, authTime: new(time.Now().Add(-time.Hour).Unix())},
		{name: "future provider proof", body: remember, wantLocation: unavailable, remember: true, failure: true, authTime: new(time.Now().Add(time.Hour).Unix())},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := "/api/v1/auth/oidc/start" + test.query

			var req *http.Request
			if test.body != "" {
				req = httptest.NewRequestWithContext(t.Context(), "POST", path, strings.NewReader(test.body))
				req.Header.Set("Origin", "https://panel.example")
				req.Header.Set("Content-Type", "application/json")
			} else {
				req = httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
			}

			start := httptest.NewRecorder()
			handler.ServeHTTP(start, req)

			target := start.Header().Get("Location")
			if test.body != "" {
				var response struct {
					URL string `json:"url"`
				}
				if err := json.Unmarshal(start.Body.Bytes(), &response); err != nil || start.Code != http.StatusOK {
					t.Fatal("OIDC POST failed", start.Code, err)
				}

				target = response.URL
			} else if start.Code != http.StatusFound {
				t.Fatal("OIDC GET did not redirect", start.Code)
			}

			authorization, err := url.Parse(target)
			if err != nil || len(start.Result().Cookies()) != 1 {
				t.Fatal("OIDC did not start", start.Code, err)
			}

			if query := authorization.Query(); query.Has("max_age") != test.remember || test.remember && query.Get("max_age") != "0" {
				t.Fatal("provider reauthentication did not match the selected policy")
			}

			claims := map[string]any{}
			if test.authTime != nil {
				claims["auth_time"] = *test.authTime
			}

			state := authorize(t, target, "browser", claims)
			request := httptest.NewRequestWithContext(t.Context(), "GET", "/api/v1/auth/oidc/callback?code=valid&state="+url.QueryEscape(state)+"&"+test.callback, nil)
			request.AddCookie(start.Result().Cookies()[0])

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != http.StatusSeeOther || response.Header().Get("Location") != test.wantLocation {
				t.Fatalf("callback returned %d %q", response.Code, response.Header().Get("Location"))
			}

			var login *http.Cookie

			for _, cookie := range response.Result().Cookies() {
				if cookie.Name == "campfire_session" {
					login = cookie
				}
			}

			if test.failure {
				if login != nil {
					t.Fatal("invalid provider proof issued a login cookie")
				}

				return
			}

			if login == nil || login.Path != "/api" || !login.HttpOnly || !login.Secure || login.SameSite != http.SameSiteStrictMode {
				t.Fatal("missing or insecure login cookie")
			}

			duration := limits.SessionLifetime
			if test.remember {
				duration = limits.PersistentSessionLifetime
			}

			session, _, err := auth.Session(t.Context(), login.Value)
			if err != nil || session.StaySignedIn != test.remember || session.ExpiresAt-session.CreatedAt != int64(duration/time.Second) || session.ExpiresAt != login.Expires.Unix() || login.MaxAge <= 0 || int64(login.MaxAge) < session.ExpiresAt-time.Now().Unix() || login.MaxAge > int(duration/time.Second) {
				t.Fatal("session or cookie policy differs from the OIDC start choice", err)
			}
		})
	}
}
