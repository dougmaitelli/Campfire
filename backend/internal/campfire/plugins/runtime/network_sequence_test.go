package runtime

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/campfire/plugins"

	"github.com/tetratelabs/wazero/experimental/wazerotest"
)

// Deliberately ignore all status codes and return OK. A guest cannot clear a
// failed step by continuing to call the host or reporting success.
func httpSequence(methods ...byte) []byte {
	code := make([]byte, 0, 19*len(methods)+2)
	for _, method := range methods {
		code = append(code, 0x41, method, 0x41, 0, 0x41, byte(len(guestURL)), 0x41, 0, 0x41, 0,
			0x41, 0, 0x41, 0, 0x41, 0, 0x10, 0, 0x1a)
	}

	return testGuest{imports: []string{"http"}, data: []byte(guestURL), code: append(code, 0x41, 0)}.module()
}

func TestSandboxHTTPTokenExchange(t *testing.T) {
	const (
		authURL     = "https://auth.example.com/token"
		auth        = "Authorization"
		credentials = "Basic abc"
		token       = "Bearer xyz"
		first       = byte(len(auth + credentials))
		second      = first + byte(len(authURL))
	)

	// Stage credentials, POST to the token endpoint, then use the response at
	// offset 96 as the API header. A third request stages no headers at all.
	guest := testGuest{imports: []string{"http", "header"}, data: []byte(auth + credentials + authURL + guestURL), code: []byte{
		0x41, 0, 0x41, byte(len(auth)), 0x41, byte(len(auth)), 0x41, byte(len(credentials)), 0x10, 1, 0x1a,
		0x41, httpPost, 0x41, first, 0x41, byte(len(authURL)), 0x41, 0, 0x41, 0, 0x41, 0xe0, 0, 0x41, 32, 0x41, 0, 0x10, 0, 0x1a,
		0x41, 0, 0x41, byte(len(auth)), 0x41, 0xe0, 0, 0x41, byte(len(token)), 0x10, 1, 0x1a,
		0x41, httpGet, 0x41, second, 0x41, byte(len(guestURL)), 0x41, 0, 0x41, 0, 0x41, 0, 0x41, 0, 0x41, 0, 0x10, 0, 0x1a,
		0x41, httpGet, 0x41, first, 0x41, byte(len(authURL)), 0x41, 0, 0x41, 0, 0x41, 0, 0x41, 0, 0x41, 0, 0x10, 0, 0x1a,
		0x41, 0,
	}}
	s := httpSandbox(t)
	s.Manifest.Network.Hosts = append(s.Manifest.Network.Hosts, "auth.example.com")

	var sends, checks int

	s.BeforeSend = func() error { checks++; return nil }
	s.network.lookup = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host == "auth.example.com." {
			return []netip.Addr{netip.MustParseAddr("8.8.4.4")}, nil
		}

		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	s.network.send = func(req *http.Request, ips []netip.Addr) (*http.Response, error) {
		sends++

		wantURL, wantHeader, wantIP := authURL, credentials, "8.8.4.4"

		switch sends {
		case 2:
			wantURL, wantHeader, wantIP = guestURL, token, "8.8.8.8"
		case 3:
			wantHeader = ""
		}

		if checks != sends || req.URL.String() != wantURL || req.Header.Get(auth) != wantHeader || ips[0].String() != wantIP {
			t.Errorf("request %d used the wrong grant, endpoint, address or credentials", sends)
		}

		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(token))}, nil
	}

	if err := s.run(t.Context(), guest.module(), true); err != nil || sends != 3 {
		t.Fatalf("token exchange made %d requests: %v", sends, err)
	}
}

func TestSandboxHTTPSequenceOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		methods  []byte
		statuses []int
		want     error
	}{
		{"five calls", []byte{httpGet, httpGet, httpPost, httpPut, httpGet}, []int{200, 200, 201, 204, 200}, nil},
		{"sixth blocked", []byte{httpGet, httpGet, httpGet, httpGet, httpGet, httpGet}, []int{200, 200, 200, 200, 200}, ErrFailed},
		{"retry after read", []byte{httpGet, httpPost, httpGet}, []int{200, 429}, ErrRetry},
		{"rejected after read", []byte{httpGet, httpPut, httpGet}, []int{200, 401}, ErrFailed},
		{"transient read", []byte{httpGet, httpGet, httpPost}, []int{200, 503}, ErrRetry},
		{"redirected read", []byte{httpGet, httpPost}, []int{302}, ErrFailed},
		{"redirected create", []byte{httpGet, httpPost, httpGet}, []int{200, 303}, ErrUnsafeRetry},
		{"redirected update", []byte{httpPut, httpGet}, []int{308}, ErrUnsafeRetry},
		{"rate limited after write and read", []byte{httpPost, httpGet, httpGet, httpGet}, []int{201, 200, 429}, ErrUnsafeRetry},
		{"rejected after write", []byte{httpPut, httpGet, httpGet}, []int{204, 403}, ErrUnsafeRetry},
		{"transport failure after write", []byte{httpPost, httpGet, httpGet}, []int{200, 0}, ErrUnsafeRetry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httpSandbox(t)
			sent := 0
			s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
				if sent >= len(tc.statuses) {
					t.Error("extra request after failure or limit")
					return nil, ErrFailed
				}

				status := tc.statuses[sent]
				sent++

				if status == 0 {
					return nil, ErrRetry
				}

				return &http.Response{StatusCode: status, Body: http.NoBody}, nil
			}

			if err := s.run(t.Context(), httpSequence(tc.methods...), true); !errors.Is(err, tc.want) || sent != len(tc.statuses) {
				t.Fatalf("sent %d: got %v, want %v", sent, err, tc.want)
			}
		})
	}
}

func TestSandboxHTTPRechecksEveryDestinationAndGrant(t *testing.T) {
	for _, reason := range []string{"revoked", "private address", "dns failure"} {
		t.Run(reason, func(t *testing.T) {
			s := httpSandbox(t)
			sent := 0
			s.network.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
				if sent > 0 {
					switch reason {
					case "private address":
						return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
					case "dns failure":
						return nil, &net.DNSError{IsTemporary: true}
					}
				}

				return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
			}
			s.BeforeSend = func() error {
				if sent > 0 && reason == "revoked" {
					return plugins.ErrConflict
				}

				return nil
			}
			s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
				sent++
				return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
			}

			if err := s.run(t.Context(), httpSequence(httpPut, httpGet, httpPost), true); !errors.Is(err, ErrUnsafeRetry) || sent != 1 {
				t.Fatalf("partial write: sent %d, got %v", sent, err)
			}
		})
	}
}

func TestSandboxHTTPBodyBudgets(t *testing.T) {
	mem := wazerotest.NewFixedMemory(maxHTTPBytes)
	mem.WriteString(0, guestURL)
	mod := wazerotest.NewModule(mem)
	ctx := t.Context()
	s := httpSandbox(t)
	sent := 0
	s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
		sent++
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	}

	for _, size := range []uint32{maxHTTPBytes - 1, 1, 1} {
		s.http(ctx, mod, httpPost, 0, uint32(len(guestURL)), 0, size, 0, 0, 0)
	}

	if sent != 2 {
		t.Fatalf("expected exactly 1 MiB in two requests, got %d requests", sent)
	}

	for _, declared := range []bool{true, false} {
		s = httpSandbox(t)
		sent = 0
		s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
			sent++

			size := 1
			if sent == 1 {
				size = maxHTTPBytes - 1
			}

			length := int64(-1)
			if declared {
				length = int64(size)
			}

			return &http.Response{StatusCode: 200, ContentLength: length, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", size)))}, nil
		}
		get := func(capacity uint32) int32 {
			return s.http(ctx, mod, httpGet, 0, uint32(len(guestURL)), 0, 0, 100, capacity, 0)
		}
		// Short guest buffer, discarded response, one byte over, sticky failure.
		if get(1) != 200 || get(0) != 200 || get(1) != -1 || get(0) != -1 || sent != 3 || mem.Bytes[100] != 0 {
			t.Fatalf("response budget not enforced (declared length: %t, sent: %d)", declared, sent)
		}
	}
}

func TestSandboxHTTPHeaderBudgets(t *testing.T) {
	for _, tc := range []struct {
		count int
		size  uint32
	}{
		{maxHeaders / 2, 1},
		{1, maxHeaderBytes/2 - 1},
	} {
		s := httpSandbox(t)
		mem := wazerotest.NewFixedMemory(65536)
		mem.WriteString(0, guestURL)
		mem.WriteString(64, strings.Repeat("x", int(tc.size)))
		mod := wazerotest.NewModule(mem)
		sent := 0
		s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
			sent++
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		}

		for range 2 {
			for i := range tc.count {
				mem.Bytes[48] = 'A' + byte(i)

				if s.header(t.Context(), mod, 48, 1, 64, tc.size) != 0 {
					t.Fatal("header rejected within budget")
				}
			}

			if s.http(t.Context(), mod, httpGet, 0, uint32(len(guestURL)), 0, 0, 0, 0, 0) != 200 {
				t.Fatal("request rejected within budget")
			}
		}

		if s.header(t.Context(), mod, 48, 1, 64, 1) != -1 || s.http(t.Context(), mod, httpGet, 0, uint32(len(guestURL)), 0, 0, 0, 0, 0) != -1 || sent != 2 {
			t.Fatal("rejected header did not prevent the next request")
		}
	}
}

func TestSandboxHTTPSharedDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := httpSandbox(t)
		start := time.Now()
		sent := 0
		s.network.send = func(req *http.Request, _ []netip.Addr) (*http.Response, error) {
			sent++
			if sent == 1 {
				time.Sleep(4 * time.Second)
				return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
			}

			<-req.Context().Done()

			return nil, req.Context().Err()
		}

		if err := s.run(t.Context(), httpSequence(httpPost, httpGet, httpGet), true); !errors.Is(err, ErrUnsafeRetry) || sent != 2 || time.Since(start) != 5*time.Second {
			t.Fatalf("sent %d over %s: %v", sent, time.Since(start), err)
		}
	})
}
