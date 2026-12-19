package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const panelTestToken = "cf_transport_test_credential"

func testPanel(handler http.HandlerFunc) *panelAPI {
	return &panelAPI{routes: handler}
}

func TestPanelTypedResponse(t *testing.T) {
	p := testPanel(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.URL.RequestURI() != "/api/v1/servers?page=1" {
			t.Error("forwarded a credential or used the wrong request target")
		}

		_, _ = io.WriteString(w, `{"name":"game"}`)
	})

	var result struct{ Name string }

	query := url.Values{"page": {"1"}}

	if err := p.request(t.Context(), http.MethodGet, "/api/v1/servers", query, nil, &result, http.StatusOK); err != nil || result.Name != "game" {
		t.Fatalf("typed response: %q, %v", result.Name, err)
	}
}

func TestPanelStatusErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{{400, "unexpected panel response"}, {403, "forbidden"}, {404, "not found"}, {409, "conflict"}} {
		p := testPanel(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Secret", panelTestToken)
			http.Error(w, panelTestToken, tc.status)
		})

		err := p.request(t.Context(), http.MethodPost, "/api/v1/action", nil, "restart", new(json.RawMessage), http.StatusAccepted)

		var pe *panelError
		if !errors.As(err, &pe) || pe.status != tc.status || pe.unknown || !strings.Contains(pe.Error(), tc.want) || strings.Contains(pe.Error(), panelTestToken) {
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
		{"timeout", 0, ""}, {"canceled", 0, ""}, {"redirect", 307, ""}, {"unavailable", 503, ""}, {"empty", 202, ""},
		{"null", 202, "null"}, {"malformed", 202, "{]"}, {"trailing", 202, "{}{}"},
		{"oversize", 202, "{}" + strings.Repeat(" ", maxPanelResponse)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32

			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)

			p := testPanel(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)

				var action string
				if err := json.NewDecoder(r.Body).Decode(&action); err != nil || action != "restart" {
					t.Error("incorrect action request")
				}

				switch tc.name {
				case "timeout":
					cancel(context.DeadlineExceeded)
				case "canceled":
					cancel(context.Canceled)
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
	p := testPanel(func(http.ResponseWriter, *http.Request) { t.Error("expired request sent") })

	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	err := p.request(ctx, http.MethodGet, "/api/v1/servers", nil, nil, new(json.RawMessage), http.StatusOK)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired read: %v", err)
	}
}
