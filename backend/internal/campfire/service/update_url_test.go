package service

import (
	"bytes"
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
)

func TestUpdateDialSharesBudgetAcrossDNSAndAddresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		lookup := func(_ context.Context, _, host string) ([]netip.Addr, error) {
			if host != "example.org." {
				t.Fatal("unexpected DNS name", host)
			}

			time.Sleep(time.Second)

			return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1")}, nil
		}

		var attempts []string

		_, err := connectPublic(t.Context(), "tcp", "example.org:443", lookup, func(ctx context.Context, _, address string) (net.Conn, error) {
			attempts = append(attempts, address)

			<-ctx.Done()

			return nil, ctx.Err()
		})
		if err == nil || time.Since(start) != 5*time.Second || strings.Join(attempts, ",") != "8.8.8.8:443,1.1.1.1:443" {
			t.Fatal("expected both addresses within one budget", attempts, time.Since(start), err)
		}
	})
}

func TestUpdateDialCancellationAndMixedAnswers(t *testing.T) {
	for _, phase := range []string{"dns", "tcp", "mixed"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			lookup := func(resolve context.Context, _, _ string) ([]netip.Addr, error) {
				if phase == "dns" {
					cancel()
					return nil, resolve.Err()
				}

				last := "1.1.1.1"
				if phase == "mixed" {
					last = "127.0.0.1"
				}

				return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr(last)}, nil
			}
			calls := 0

			_, err := connectPublic(ctx, "tcp", "example.org:443", lookup, func(attempt context.Context, _, _ string) (net.Conn, error) {
				calls++

				cancel()

				return nil, attempt.Err()
			})
			if phase == "mixed" {
				if calls != 0 || !errors.Is(err, errNonPublicUpdateAddress) {
					t.Fatal("dialed a mixed answer", calls, err)
				}

				return
			}

			want := 0
			if phase == "tcp" {
				want = 1
			}

			if calls != want || !errors.Is(err, context.Canceled) {
				t.Fatal("dial did not stop with request", calls, err)
			}
		})
	}
}

func TestPluginUpdateRedirects(t *testing.T) {
	const source = "https://example.org/update?channel=private"

	for _, target := range []string{
		"http://cdn.example.org/latest", "https://localhost/latest", "https://user:secret@example.org/",
		"https://169.254.169.254/", "https://example.org:8443/", "https://[::1]/", "https://cdn.example.org/latest",
	} {
		calls := 0
		transport := definitionTransport(func(req *http.Request) (*http.Response, error) {
			calls++

			if req.Header.Get("Referer") != "" || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
				t.Fatal("leaked credentials or publisher source")
			}

			if calls == 1 {
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {target}}, Body: http.NoBody}, nil
			}

			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("release"))}, nil
		})

		data, err := downloadPluginPackage(t.Context(), source, transport)
		if target == "https://cdn.example.org/latest" {
			if err != nil || string(data) != "release" || calls != 2 {
				t.Fatal("public redirect failed", calls, err)
			}
		} else if err == nil || calls != 1 {
			t.Error("unsafe redirect", target, err, calls)
		}
	}
}

func TestPluginUpdateTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := definitionTransport(func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		})

		data, err := downloadPluginPackage(t.Context(), "https://example.org/latest", transport)
		if !errors.Is(err, context.DeadlineExceeded) || len(data) != 0 {
			t.Fatal("stalled publisher did not time out", err)
		}
	})
}

func TestPluginUpdateDownloadLimit(t *testing.T) {
	body := make([]byte, plugins.MaxPackageBytes+1)
	for _, length := range []int{plugins.MaxPackageBytes, plugins.MaxPackageBytes + 1, -1} {
		payload := body
		if length >= 0 {
			payload = body[:length]
		}

		transport := definitionTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(length), Body: io.NopCloser(bytes.NewReader(payload))}, nil
		})

		data, err := downloadPluginPackage(t.Context(), "https://example.org/latest", transport)
		if length == plugins.MaxPackageBytes {
			if err != nil || len(data) != length {
				t.Fatal("rejected exact limit", err)
			}
		} else if err == nil || len(data) != 0 {
			t.Fatal("accepted oversized response", length)
		}
	}
}
