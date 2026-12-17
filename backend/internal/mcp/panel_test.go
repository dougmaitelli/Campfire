package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const panelTestToken = "cf_transport_test_credential"

func trustedTestPanel(t *testing.T, handler http.HandlerFunc) (*Panel, *httptest.Server) {
	t.Helper()

	s := httptest.NewTLSServer(handler)
	t.Cleanup(s.Close)

	p, err := NewPanel(s.URL, panelTestToken)
	if err != nil {
		t.Fatal(err)
	}

	p.client.Transport = s.Client().Transport

	return p, s
}

func TestPanelConfiguration(t *testing.T) {
	for _, origin := range []string{"", "/", "http://example.com", "https:///", "https://example.com:0", "https://example.com:65536", "https://example.com:", "https://" + panelTestToken + "@example.com", "https://example.com/%2F", "https://example.com/base", "https://example.com?", "https://example.com#"} {
		if _, err := NewPanel(origin, panelTestToken); err == nil || strings.Contains(err.Error(), panelTestToken) {
			t.Fatal("invalid origin accepted or leaked")
		}
	}

	for _, token := range []string{"", " ", "token with spaces", "secret\r\nInjected: secret", "bad\x00token", "unicodeé"} {
		if _, err := NewPanel("https://localhost/", token); err == nil || (len(token) > 1 && strings.Contains(err.Error(), token)) {
			t.Fatal("invalid credential accepted or leaked")
		}
	}
}

func TestPanelTLSAndTypedResponse(t *testing.T) {
	p, s := trustedTestPanel(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+panelTestToken || r.URL.RequestURI() != "/api/v1/servers?page=1" {
			t.Error("wrong credential or request target")
		}

		_, _ = io.WriteString(w, `{"name":"game"}`)
	})

	untrusted, err := NewPanel(s.URL, panelTestToken)
	if err != nil {
		t.Fatal(err)
	}

	var result struct{ Name string }

	query := url.Values{"page": {"1"}}
	if err := untrusted.request(t.Context(), http.MethodGet, "/api/v1/servers", query, nil, &result, http.StatusOK); err == nil || strings.Contains(err.Error(), s.URL) {
		t.Fatal("untrusted TLS connection accepted or URL leaked")
	}

	if err := p.request(t.Context(), http.MethodGet, "/api/v1/servers", query, nil, &result, http.StatusOK); err != nil || result.Name != "game" {
		t.Fatalf("typed response: %q, %v", result.Name, err)
	}
}

func TestPanelRejectsRedirects(t *testing.T) {
	p, _ := trustedTestPanel(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/servers" {
			t.Error("followed redirect")
		}

		http.Redirect(w, r, "/redirect", http.StatusTemporaryRedirect)
	})

	var result json.RawMessage

	err := p.request(t.Context(), http.MethodGet, "/api/v1/servers", nil, nil, &result, http.StatusOK)

	var pe *panelError
	if !errors.As(err, &pe) || pe.status != http.StatusTemporaryRedirect {
		t.Fatalf("redirect: %v", err)
	}
}

func TestPanelStatusErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{{401, "unauthorized"}, {403, "forbidden"}, {404, "not found"}, {409, "conflict"}, {429, "rate limit"}} {
		p, s := trustedTestPanel(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Secret", panelTestToken)
			http.Error(w, panelTestToken, tc.status)
		})

		err := p.request(t.Context(), http.MethodPost, "/api/v1/action", nil, "restart", new(json.RawMessage), http.StatusAccepted)

		var pe *panelError
		if !errors.As(err, &pe) || pe.status != tc.status || pe.unknown || !strings.Contains(pe.Error(), tc.want) || strings.Contains(pe.Error(), panelTestToken) || strings.Contains(pe.Error(), s.URL) {
			t.Fatalf("incorrect or unsafe error for status %d", tc.status)
		}
	}
}

func TestPanelAmbiguousPowerIsNeverReplayed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"lost", 0, ""}, {"timeout", 0, ""}, {"canceled", 0, ""}, {"proxy", 502, ""}, {"empty", 202, ""},
		{"null", 202, "null"}, {"malformed", 202, "{]"}, {"trailing", 202, "{}{}"},
		{"oversize", 202, "{}" + strings.Repeat(" ", maxPanelResponse)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32

			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)

			// Keep the handler from sending an implicit 200 before the client observes cancellation.
			requestDone := make(chan struct{})
			defer close(requestDone)

			p, _ := trustedTestPanel(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)

				var action string
				if err := json.NewDecoder(r.Body).Decode(&action); err != nil || action != "restart" {
					t.Error("incorrect action request")
				}

				switch tc.name {
				case "lost":
					panic(http.ErrAbortHandler)
				case "timeout":
					// Expire only after dispatch; TCP/TLS setup is not under test.
					cancel(context.DeadlineExceeded)
					<-requestDone
				case "canceled":
					cancel(context.Canceled)
					<-requestDone
				default:
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				}
			})

			err := p.request(ctx, http.MethodPost, "/api/v1/action", nil, "restart", new(json.RawMessage), http.StatusAccepted)

			var pe *panelError
			if !errors.As(err, &pe) || !pe.unknown || !strings.Contains(pe.Error(), "outcome unknown") || calls.Load() != 1 {
				t.Fatalf("calls=%d, error=%v", calls.Load(), err)
			}

			if tc.name == "timeout" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("missing timeout: %v", err)
			}

			if tc.name == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("missing cancellation: %v", err)
			}
		})
	}
}

func TestPanelExpiredRead(t *testing.T) {
	p, _ := trustedTestPanel(t, func(http.ResponseWriter, *http.Request) { t.Error("expired request sent") })

	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	err := p.request(ctx, http.MethodGet, "/api/v1/servers", nil, nil, new(json.RawMessage), http.StatusOK)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired read: %v", err)
	}
}
