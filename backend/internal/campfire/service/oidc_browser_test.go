package service_test

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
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

func TestPluginLoginCookieIsolation(t *testing.T) {
	origin, err := panelorigin.Parse("127.0.0.1:8080", "https://Panel.example:443/")
	if err != nil {
		t.Fatal(err)
	}

	auth, original, authorize := service.PluginBrowserFixture(t, origin.URL)
	handler := api.New(nil, nil, nil).WithAuthentication(auth, origin).Handler()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	panel, _ := url.Parse(origin.URL)
	jar.SetCookies(panel, []*http.Cookie{{Name: "campfire_session", Value: original, Path: "/api"}})

	request := func(method, path, body, csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, origin.URL+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", origin.URL)
			r.Header.Set("X-CSRF-Token", csrf)
		}

		for _, c := range jar.Cookies(r.URL) {
			r.AddCookie(c)
		}

		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		jar.SetCookies(r.URL, w.Result().Cookies())

		return w
	}

	checkSession := func(linked bool) (string, []service.LoginOption) {
		t.Helper()

		var state struct {
			CSRF    string                `json:"csrf_token"`
			Options []service.LoginOption `json:"login_providers"`
		}

		w := request("GET", "/api/v1/auth/session", "", "")
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &state) != nil || state.CSRF == "" || len(state.Options) != 2 || state.Options[0].Linked != linked || state.Options[1].Linked {
			t.Fatal("unexpected session or provider links", w.Code)
		}

		return state.CSRF, state.Options
	}

	var first string

	csrf, providers := checkSession(false)
	for _, provider := range providers {
		path := "/api/v1/auth/plugins/" + provider.ID
		w := request("POST", path+"/link", `{"revision":"`+provider.Revision+`"}`, csrf)

		var result struct {
			URL string `json:"url"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal("link did not start", w.Code)
		}

		u, err := url.Parse(result.URL)
		if err != nil || u.Query().Get("redirect_uri") != "https://panel.example"+path+"/callback" {
			t.Fatal("wrong callback URL")
		}

		if provider.ID == "example.first" {
			first = path + "/callback?code=valid&state=" + url.QueryEscape(authorize(result.URL))
		}
	}

	// Cancelling the second tab must not consume the first tab's binding.
	request("GET", "/api/v1/auth/plugins/example.second/callback?error=access_denied", "", "")

	w := request("GET", first, "", "")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatal("first link lost after second provider callback", w.Code)
	}

	if _, _, err := auth.Session(t.Context(), original); err == nil {
		t.Fatal("link did not rotate the browser session")
	}

	checkSession(true)

	if replay := request("GET", first, "", ""); replay.Header().Get("Location") != "/?provider_error=1" {
		t.Fatal("callback replay accepted")
	}
}

func TestOIDCBrowserBindsSessionPolicyAndInboxToStart(t *testing.T) {
	auth, authorize := service.OIDCBrowserFixture(t)

	origin, err := panelorigin.Parse("127.0.0.1:8080", "https://panel.example")
	if err != nil {
		t.Fatal(err)
	}

	handler := api.New(nil, nil, nil).WithAuthentication(auth, origin).Handler()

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
