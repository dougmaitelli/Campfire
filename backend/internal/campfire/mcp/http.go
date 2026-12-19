package mcp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The SDK accepts batches for legacy clients. Reject them on the first JSON
// token, inside the SDK's body limit, without buffering the request twice.
type singleMessageBody struct {
	io.ReadCloser
	started bool
}

func (b *singleMessageBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if !b.started {
		if data := bytes.TrimLeft(p[:n], " \t\r\n"); len(data) != 0 {
			if data[0] == '[' {
				return 0, errors.New("MCP batches are not supported")
			}

			b.started = true
		}
	}

	return n, err
}

// The SDK replaces the panel's cache headers before writing a tool result.
type privateResponse struct{ http.ResponseWriter }

func (w privateResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w privateResponse) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.ResponseWriter.WriteHeader(status)
}

func (w privateResponse) Write(data []byte) (int, error) {
	w.Header().Set("Cache-Control", "no-store, no-transform")
	return w.ResponseWriter.Write(data)
}

type requestContextKey struct{}

func httpsAuthority(host string) string {
	if strings.HasSuffix(host, ":443") {
		if _, _, err := net.SplitHostPort(host); err == nil {
			return strings.TrimSuffix(host, ":443")
		}
	}

	return host
}

// Handler serves stateless MCP requests. The SDK propagates the authenticated
// request context, so cached tool definitions contain no credentials.
func Handler(routes http.Handler, publicOrigin string) http.Handler {
	panel := &panelAPI{routes: routes}
	// Only five booleans form the cache key, never arbitrary client input.
	servers := make(map[toolOptions]*sdk.Server)

	var mu sync.Mutex

	serverFor := func(r *http.Request) *sdk.Server {
		opts, ok := capabilities(r.Header.Values("Campfire-MCP-Capabilities"))
		if !ok {
			return nil // The SDK rejects unknown capability requests with HTTP 400.
		}

		mu.Lock()
		defer mu.Unlock()

		if servers[opts] == nil {
			servers[opts] = newServer(panel, opts)
		}

		return servers[opts]
	}

	opts := sdk.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20,
		PropagateRequestCancellation: true,
	}

	direct := sdk.NewStreamableHTTPHandler(serverFor, &opts)
	proxied := direct

	// A reverse proxy can forward its public Host to a loopback listener.
	// Accept only that extra host; retain SDK rebinding protection otherwise.
	publicHost, https := strings.CutPrefix(publicOrigin, "https://")
	if https {
		publicHost = httpsAuthority(publicHost)
		opts.DisableLocalhostProtection = true
		proxied = sdk.NewStreamableHTTPHandler(serverFor, &opts)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The SDK reads the body before starting the tool timer. Allow the
		// panel's 15s read budget and another 5s to deliver a timeout result.
		deadline := time.Now().Add(toolTimeout + 20*time.Second)
		if err := http.NewResponseController(w).SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
			http.Error(w, "cannot set MCP response deadline", http.StatusInternalServerError)
			return
		}

		handler := direct
		if https && strings.EqualFold(httpsAuthority(r.Host), publicHost) {
			handler = proxied
		}

		// Legacy SDK sessions detach cancellation from the HTTP request.
		ctx := context.WithValue(r.Context(), requestContextKey{}, r.Context())
		req := r.WithContext(ctx)
		req.Body = &singleMessageBody{ReadCloser: r.Body}
		handler.ServeHTTP(privateResponse{w}, req)
	})
}

func capabilities(headers []string) (toolOptions, bool) {
	var opts toolOptions

	for _, header := range headers {
		for name := range strings.SplitSeq(header, ",") {
			switch strings.TrimSpace(name) {
			case "power":
				opts.Power = true
			case "console":
				opts.Console = true
			case "create-server":
				opts.CreateServer = true
			case "create-schedule":
				opts.CreateSchedule = true
			case "create-backup":
				opts.CreateBackup = true
			default:
				return toolOptions{}, false
			}
		}
	}

	return opts, true
}
