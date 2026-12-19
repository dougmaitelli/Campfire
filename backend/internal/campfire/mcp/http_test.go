package mcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const inventoryCall = `{"jsonrpc":"2.0","method":"tools/call","id":1,"params":{"name":"list_servers","arguments":{}}}`

func mcpPost(ctx context.Context, body io.Reader) *http.Request {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	return req
}

func TestRejectBatchBeforeDispatch(t *testing.T) {
	var calls atomic.Int32

	handler := Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
	}), "")

	for _, version := range []string{"", "2025-03-26", "2025-11-25"} {
		body := io.MultiReader(strings.NewReader(" \n\t"), strings.NewReader("["+inventoryCall+"]"))

		req := mcpPost(t.Context(), body)
		if version != "" {
			req.Header.Set("Mcp-Protocol-Version", version)
		}

		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)

		if res.Code != http.StatusBadRequest || calls.Load() != 0 {
			t.Errorf("version %q: got HTTP %d and %d dispatched operations", version, res.Code, calls.Load())
		}
	}
}

func TestRequestBodyLimitBeforeDispatch(t *testing.T) {
	var calls atomic.Int32

	handler := Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)

		_, _ = io.WriteString(w, `{"items":[],"pagination":{"page":1,"page_size":20,"total_items":0,"total_pages":0}}`)
	}), "")

	const limit = 1 << 20

	padding := strings.Repeat(" ", limit+1-len(inventoryCall))

	for _, tc := range []struct {
		size, status int
		wantCalls    int32
	}{
		{limit + 1, http.StatusRequestEntityTooLarge, 0},
		{limit, http.StatusOK, 1},
	} {
		// Unknown Content-Length: the limit must apply while reading, even
		// when JSON whitespace and the actual call arrive separately.
		body := io.MultiReader(strings.NewReader(padding[:tc.size-len(inventoryCall)]), strings.NewReader(inventoryCall))
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, mcpPost(t.Context(), body))

		if res.Code != tc.status || calls.Load() != tc.wantCalls {
			t.Fatalf("%d bytes: got HTTP %d and %d dispatched operations", tc.size, res.Code, calls.Load())
		}
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline

	return nil
}

func (w *deadlineRecorder) Write(p []byte) (int, error) {
	if !time.Now().Before(w.deadline) {
		return 0, context.DeadlineExceeded
	}

	return w.ResponseRecorder.Write(p)
}

func TestToolDeadlineAndLegacyDisconnect(t *testing.T) {
	for _, scenario := range []string{"deadline", "disconnect"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				observed := make(chan error, 1)
				handler := Handler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					if scenario == "disconnect" {
						cancel()
					}

					<-r.Context().Done()

					observed <- r.Context().Err()
				}), "")

				start := time.Now()
				res := &deadlineRecorder{httptest.NewRecorder(), start.Add(40 * time.Second)}
				handler.ServeHTTP(res, mcpPost(ctx, strings.NewReader(inventoryCall)))

				err := <-observed
				if scenario == "disconnect" {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("disconnected tool kept running until %v", err)
					}

					return
				}

				if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) <= 30*time.Second || time.Since(start) > 40*time.Second || !strings.Contains(res.Body.String(), "panel request timed out") {
					t.Fatalf("deadline after %s: %v, result %s", time.Since(start), err, res.Body)
				}
			})
		})
	}
}

func TestToolPanicIsIsolated(t *testing.T) {
	var calls atomic.Int32

	handler := Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) <= 2 {
			panic("PRIVATE_SENTINEL")
		}

		_, _ = io.WriteString(w, `{"items":[],"pagination":{"page":1,"page_size":20,"total_items":0,"total_pages":0}}`)
	}), "")

	const power = `{"jsonrpc":"2.0","method":"tools/call","id":2,"params":{"name":"set_server_power","arguments":{"server_id":"game","action":"stop"}}}`

	for i, body := range []string{inventoryCall, power, inventoryCall} {
		req := mcpPost(t.Context(), strings.NewReader(body))
		req.Header.Set("Campfire-MCP-Capabilities", "power")

		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)

		result := res.Body.String()
		if res.Code != http.StatusOK || strings.Contains(result, "PRIVATE_SENTINEL") || strings.Contains(result, "outcome unknown") != (i == 1) {
			t.Fatalf("unexpected panic handling: %s", result)
		}

		if i < 2 && !strings.Contains(result, "internal tool error") || i == 2 && !strings.Contains(result, `"items":[]`) {
			t.Fatalf("unexpected response for call %d: %s", i, result)
		}
	}
}

func TestLoopbackWithReverseProxy(t *testing.T) {
	server := httptest.NewServer(Handler(http.NotFoundHandler(), "https://panel.example.com"))
	defer server.Close()

	for _, tc := range []struct {
		host string
		want int
	}{
		{"panel.example.com", http.StatusOK},
		{"Panel.Example.com:443", http.StatusOK},
		{"panel.example.com:8443", http.StatusForbidden},
		{"untrusted.example.com", http.StatusForbidden},
		{"untrusted.example.com:443", http.StatusForbidden},
		{"localhost", http.StatusOK},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"tools/list","id":1}`))
		if err != nil {
			t.Fatal(err)
		}

		req.Host = tc.host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")

		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}

		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if err != nil || resp.StatusCode != tc.want || tc.want == http.StatusOK && !strings.Contains(string(body), `"list_servers"`) {
			t.Errorf("host %s: status %d, want %d with corresponding tool visibility: %v", tc.host, resp.StatusCode, tc.want, err)
		}
	}
}
