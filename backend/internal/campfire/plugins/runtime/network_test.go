package runtime

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"campfire/internal/shared/utils"
)

func TestSandboxPublicDestinations(t *testing.T) {
	for _, address := range []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "100.100.100.200", "127.0.0.1", "168.63.129.16",
		"169.254.169.254", "172.16.0.1", "192.0.0.1", "192.168.1.1", "198.18.1.1", "203.0.113.1",
		"224.0.0.1", "240.0.0.1", "::", "::1", "::ffff:127.0.0.1", "::ffff:192.168.0.1",
		"64:ff9b::a00:1", "2001::1", "2001:db8::1", "2002:7f00:1::", "fc00::1", "fe80::1", "ff02::1",
	} {
		if utils.IsPublicIP(netip.MustParseAddr(address)) {
			t.Errorf("allowed %s", address)
		}
	}

	for _, address := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !utils.IsPublicIP(netip.MustParseAddr(address)) {
			t.Errorf("blocked %s", address)
		}
	}
}

const guestURL = "https://api.example.com/message"

func httpGuest(method byte, address, body string, headers [][2]string, outCap byte, after ...byte) []byte {
	// The fixture stores the response length at 56 and its bytes at 60.
	n := byte(len(address))
	data := []byte(address + body)
	call := make([]byte, 0, 19*len(headers)+18+len(after))

	for _, pair := range headers {
		for _, field := range pair {
			// Three-byte signed LEB128 covers all offsets in a memory page.
			for _, x := range [...]int{len(data), len(field)} {
				call = append(call, 0x41, byte(x)|0x80, byte(x>>7)|0x80, byte(x>>14))
			}

			data = append(data, field...)
		}

		// Ignore header errors deliberately: the host must still block the send.
		call = append(call, 0x10, 1, 0x1a)
	}

	call = append(call, 0x41, method, 0x41, 0, 0x41, n, 0x41, n, 0x41, byte(len(body)), 0x41, 60, 0x41, outCap, 0x41, 56, 0x10, 0)

	return testGuest{imports: []string{"http", "header"}, data: data, code: append(call, after...)}.module()
}

func httpSandbox(t *testing.T) *sandbox {
	s := &sandbox{Invocation: runtimeInvocation()}
	s.Manifest.Permissions = append(s.Manifest.Permissions, "http")
	s.Manifest.Network.Hosts = []string{"api.example.com"}
	s.BeforeSend = func() error { return nil }
	s.network.lookup = func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip" || host != "api.example.com." {
			t.Errorf("unexpected DNS lookup %q %q", network, host)
		}

		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}

	return s
}

func TestSandboxRejectsBeforeSend(t *testing.T) {
	for _, address := range []string{
		"http://api.example.com/", "https://api.example.com:8080/", "https://user@api.example.com/",
		"https://api.example.com.evil.net/", "https://other.api.example.com/", "https://api.example.com./",
		"https://127.0.0.1/", "https://[::1]/", "https://api.example.com/#fragment", "https://evil.net/",
	} {
		s := httpSandbox(t)

		s.network.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
			t.Errorf("resolved forbidden URL %q", address)
			return nil, nil
		}
		if err := s.run(t.Context(), httpGuest(httpGet, address, "", nil, 0, 0x1a, 0x41, 0), true); !errors.Is(err, ErrFailed) {
			t.Errorf("%s: got %v", address, err)
		}
	}

	for _, tc := range []struct {
		ips  []netip.Addr
		want error
	}{
		{nil, ErrRetry},
		{[]netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("10.1.1.1")}, ErrFailed},
	} {
		s := httpSandbox(t)
		s.network.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return tc.ips, nil }

		s.BeforeSend = func() error {
			t.Error("marked a rejected request as sending")
			return ErrFailed
		}
		if err := s.run(t.Context(), httpGuest(httpPut, guestURL, "{}", nil, 0, 0x1a, 0x41, 0), true); !errors.Is(err, tc.want) {
			t.Errorf("%v: got %v, want %v", tc.ips, err, tc.want)
		}
	}
}

func TestSandboxHTTPMethods(t *testing.T) {
	for _, tc := range []struct {
		method                  byte
		body, contentType, want string
	}{
		{1, "", "", http.MethodGet},
		{2, "a=hello+world", "application/x-www-form-urlencoded", http.MethodPost},
		{3, "\x00\xff\x01", "application/octet-stream", http.MethodPut},
		{httpPost, "--file--\r\n", "multipart/form-data; boundary=file", http.MethodPost},
		{httpPost, "plain text", "text/plain; charset=utf-8", http.MethodPost},
		{httpPut, "<data/>", "application/xml", http.MethodPut},
		{httpPut, "", "", http.MethodPut},
		{0, "", "", ""},
		{4, "{}", "", ""},
		{httpGet, "{}", "", ""},
	} {
		headers := [][2]string{{"authorization", "Bearer sample"}, {"X-Api-Key", "key"}}
		if tc.contentType != "" {
			headers = append(headers, [2]string{"Content-Type", tc.contentType})
		}

		s := httpSandbox(t)
		marked, sent := false, false
		s.BeforeSend = func() error { marked = true; return nil }
		s.network.send = func(req *http.Request, _ []netip.Addr) (*http.Response, error) {
			sent = true

			if !marked || req.Method != tc.want || req.URL.RawQuery != "id=42" {
				t.Errorf("method %d: unexpected request %s %s", tc.method, req.Method, req.URL)
			}

			if req.Header.Get("Authorization") != "Bearer sample" || req.Header.Get("X-Api-Key") != "key" || req.Header.Get("Content-Type") != tc.contentType {
				t.Error("application headers changed")
			}

			if tc.want == http.MethodGet {
				if req.Body != nil {
					t.Error("GET sent a body")
				}
			} else if data, err := io.ReadAll(req.Body); err != nil || string(data) != tc.body {
				t.Errorf("unexpected body: %q, %v", data, err)
			}

			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		}

		guest := httpGuest(tc.method, guestURL+"?id=42", tc.body, headers, 0, 0x1a, 0x41, 0)
		err := s.run(t.Context(), guest, true)

		if tc.want == "" {
			if !errors.Is(err, ErrFailed) || marked || sent {
				t.Errorf("accepted method %d with body %q", tc.method, tc.body)
			}
		} else if err != nil || !sent {
			t.Errorf("%s did not complete: %v", tc.want, err)
		}
	}
}

func TestSandboxRejectsUnsafeHeadersBeforeLookup(t *testing.T) {
	reject := func(headers ...[2]string) {
		t.Helper()

		s := httpSandbox(t)
		s.network.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
			t.Error("resolved a request with invalid headers")
			return nil, nil
		}

		guest := httpGuest(httpPost, guestURL, "body", headers, 0, 0x1a, 0x41, 0)
		if err := s.run(t.Context(), guest, true); !errors.Is(err, ErrFailed) {
			t.Errorf("invalid headers starting with %q returned %v", headers[0][0], err)
		}
	}

	for _, name := range []string{
		"hOsT", "content-length", "Connection", "TRANSFER-ENCODING", "Upgrade", "Trailer", "TE",
		"Keep-Alive", "Expect", "HTTP2-Settings", "Proxy-Authorization", "Proxy-Connection",
		"Forwarded", "X-Forwarded-Host", "X-HTTP-Method-Override", "Content_Length",
		"", "Bad Name", ":authority", "Name\r\nHost",
	} {
		reject([2]string{name, "value"})
	}

	for _, value := range []string{"", "text", "*/*", "text/plain; charset", "text/plain\r\nHost: bad"} {
		reject([2]string{"Content-Type", value})
	}

	reject([2]string{"Authorization", "token\nX-Other: value"})
	reject([2]string{"X-Token", "a\x00b"})
	reject([2]string{"Authorization", "one"}, [2]string{"AUTHORIZATION", "two"})
	reject([2]string{"A", "first"}, [2]string{"B", strings.Repeat("x", maxHeaderBytes-6)})

	var headers [maxHeaders + 1][2]string
	for i := range headers {
		headers[i] = [2]string{"X-" + strconv.Itoa(i), "1"}
	}

	reject(headers[:]...)
}

func TestSandboxDeliveryBoundary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		after  []byte
		want   error
	}{
		{"success", 200, []byte{0x1a, 0x41, 0}, nil},
		{"request rejected", 400, []byte{0x1a, 0x41, 0}, ErrFailed},
		{"redirect", 307, []byte{0x1a, 0x41, 0}, ErrUnsafeRetry},
		{"rate limited", 429, []byte{0x1a, 0x41, 1}, ErrRetry},
		{"provider error", 500, []byte{0x1a, 0x41, 2}, ErrUnsafeRetry},
		{"transport error", 0, []byte{0x1a, 0x41, 0}, ErrUnsafeRetry},
		{"trap after success", 200, []byte{0}, ErrUnsafeRetry},
		{"retry after success", 200, []byte{0x1a, 0x41, 2}, ErrUnsafeRetry},
		{"response limit", 200, []byte{0x1a, 0x41, 0}, ErrUnsafeRetry},
		{"lost lease", 200, []byte{0x1a, 0x41, 0}, ErrFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httpSandbox(t)
			marked, sent := false, false
			s.BeforeSend = func() error {
				if tc.name == "lost lease" {
					return errors.New("internal reason")
				}

				marked = true

				return nil
			}

			s.network.send = func(req *http.Request, ips []netip.Addr) (*http.Response, error) {
				data, err := io.ReadAll(req.Body)
				if !marked || sent || len(ips) != 1 || ips[0].String() != "8.8.8.8" || req.Method != http.MethodPost ||
					req.URL.String() != guestURL || req.Header.Get("Content-Type") != "application/json" || err != nil || string(data) != "{}" {
					t.Error("invalid or unmarked request")
				}

				sent = true

				if tc.status == 0 {
					return nil, errors.New("URL with secret")
				}

				var body io.Reader = strings.NewReader("body")
				if tc.name == "response limit" {
					body = bytes.NewReader(make([]byte, maxHTTPBytes+1))
				}

				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(body)}, nil
			}

			headers := [][2]string{{"Content-Type", "application/json"}}
			if got := s.run(t.Context(), httpGuest(httpPost, guestURL, "{}", headers, 0, tc.after...), true); !errors.Is(got, tc.want) || sent != (tc.name != "lost lease") {
				t.Fatalf("sent %t, got %v, want %v", sent, got, tc.want)
			}
		})
	}
}

func TestSandboxPinnedDelivery(t *testing.T) {
	for _, tc := range []struct {
		name     string
		want     error
		requests int32
	}{
		{"connection refused", ErrRetry, 0},
		{"handshake interrupted", ErrRetry, 0},
		{"invalid certificate", ErrFailed, 0},
		{"lost response", ErrUnsafeRetry, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dials, requests atomic.Int32

			server := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				data, err := io.ReadAll(r.Body)
				if err != nil || string(data) != "{}" {
					t.Errorf("reading request: %q, %v", data, err)
				}

				requests.Add(1)
				panic(http.ErrAbortHandler) // Drop the connection before responding.
			}))
			if tc.name == "handshake interrupted" {
				server.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
					return nil, errors.New("handshake interrupted")
				}}
			}

			server.StartTLS()
			defer server.Close()

			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())

			dialer := tls.Dialer{Config: &tls.Config{RootCAs: roots}}
			if tc.name == "invalid certificate" {
				dialer.Config.ServerName = "wrong.example.org"
			}

			s := httpSandbox(t)
			marked := false
			s.BeforeSend = func() error { marked = true; return nil }
			s.network.send = func(req *http.Request, ips []netip.Addr) (*http.Response, error) {
				return roundTripPinned(req, ips, func(ctx context.Context, network, address string) (net.Conn, error) {
					if dials.Add(1) != 1 || !marked || network != "tcp" || address != "8.8.8.8:443" {
						t.Errorf("unexpected dial: marked=%t %s %s", marked, network, address)
					}

					if tc.name == "connection refused" {
						return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
					}

					return dialer.DialContext(ctx, network, server.Listener.Addr().String())
				})
			}

			guest := httpGuest(httpPost, guestURL, "{}", nil, 0, 0x1a, 0x41, 0)
			if err := s.run(t.Context(), guest, true); !errors.Is(err, tc.want) || dials.Load() != 1 || requests.Load() != tc.requests {
				t.Fatalf("got %v, %d dials, %d requests; want %v, one dial, %d requests", err, dials.Load(), requests.Load(), tc.want, tc.requests)
			}
		})
	}
}

func TestDialPinnedReservesTimeForAlternate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		client, server := net.Pipe()
		defer func() { _ = client.Close() }()
		defer func() { _ = server.Close() }()

		ips := []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111"), netip.MustParseAddr("8.8.8.8")}
		stalled := false

		conn, err := dialPinned(ctx, ips, func(attempt context.Context, _, address string) (net.Conn, error) {
			switch address {
			case "[2606:4700:4700::1111]:443":
				<-attempt.Done()

				stalled = true

				return nil, attempt.Err()
			case "8.8.8.8:443":
				if err := attempt.Err(); err != nil {
					return nil, err
				}

				return client, nil
			default:
				t.Fatalf("unexpected dial %q", address)
				return nil, ErrFailed
			}
		})
		if !stalled || conn != client || err != nil || ctx.Err() != nil {
			t.Fatalf("alternate unavailable after stall: dial=%v, invocation=%v", err, ctx.Err())
		}
	})
}

func TestDialPinnedStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	ips := []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("8.8.4.4")}
	calls := 0

	_, err := dialPinned(ctx, ips, func(attempt context.Context, _, _ string) (net.Conn, error) {
		calls++

		cancel()

		return nil, attempt.Err()
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("got %v after %d dials, want cancellation after one", err, calls)
	}
}

func TestSandboxInterruptedGETBody(t *testing.T) {
	for _, capacity := range []byte{0, 4} {
		for _, tc := range []struct {
			body  string
			wrote bool
			want  error
		}{
			{"ab", false, ErrRetry},
			{"ab", true, ErrUnsafeRetry},
			{"abc", false, ErrFailed},
		} {
			s := httpSandbox(t)
			s.wrote = tc.wrote
			s.responseBytes = maxHTTPBytes - 2
			s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
				body := io.MultiReader(strings.NewReader(tc.body), iotest.ErrReader(io.ErrUnexpectedEOF))
				return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(body)}, nil
			}

			module := httpGuest(httpGet, guestURL, "", nil, capacity, 0x1a, 0x41, 0)
			if got := s.run(t.Context(), module, true); !errors.Is(got, tc.want) {
				t.Errorf("capacity %d, body %q, wrote %t: got %v, want %v", capacity, tc.body, tc.wrote, got, tc.want)
			}
		}
	}
}

func TestSandboxHTTPStatusAndBuffer(t *testing.T) {
	for _, capacity := range []byte{0, 1, 4} {
		s := httpSandbox(t)
		calls := 0
		s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader("body"))}, nil
		}
		// The GET returns 201 and four bytes even for short buffers.
		// The next request can reuse the same URL and response buffer.
		expected := byte(0)
		if capacity == 4 {
			expected = 'b'
		}

		after := []byte{
			0x41, 0xc9, 1, 0x47,
			0x41, 60, 0x2d, 0, 0, 0x41, expected | 0x80, 0, 0x47, 0x72,
			0x41, 56, 0x28, 2, 0, 0x41, 4, 0x47, 0x72,
			0x41, httpGet, 0x41, 0, 0x41, byte(len(guestURL)), 0x41, 0, 0x41, 0, 0x41, 60, 0x41, capacity, 0x41, 56, 0x10, 0,
			0x41, 0xc9, 1, 0x47, 0x72,
		}
		if err := s.run(t.Context(), httpGuest(httpGet, guestURL, "", nil, capacity, after...), true); err != nil || calls != 2 {
			t.Errorf("capacity %d: %d calls, error %v", capacity, calls, err)
		}
	}
}
