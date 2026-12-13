package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func panelReleaseResponse(tag string) *http.Response {
	body := fmt.Sprintf(`{"tag_name":%q,"draft":false,"prerelease":false}`, tag)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestPanelUpdateVersionComparison(t *testing.T) {
	calls := 0

	cache := panelReleaseCache{client: &http.Client{Transport: definitionTransport(func(r *http.Request) (*http.Response, error) {
		calls++

		if r.Method != http.MethodGet || r.URL.String() != "https://api.github.com/repos/dougmaitelli/Campfire/releases/latest" {
			t.Errorf("unexpected release request: %s %s", r.Method, r.URL)
		}

		return panelReleaseResponse("v1.10.0"), nil
	})}}
	for _, current := range []string{"dev", "dev-123abcd", "unknown", "", "1.2.3", "v1.2.3+build", "v1.2.3-rc.01", "v1.2.3-a..b", "v" + strings.Repeat("1", 60) + ".0.0"} {
		if got := cache.available(t.Context(), current); got != "" || calls != 0 {
			t.Fatalf("untagged build %q: available=%q, requests=%d", current, got, calls)
		}
	}

	for _, tc := range []struct{ current, want string }{
		{"v1.9.12", "v1.10.0"}, {"v1.10.0-rc.1", "v1.10.0"}, {"v1.10.0", ""}, {"v1.11.0", ""}, {"v2.0.0-beta.1", ""},
	} {
		if got := cache.available(t.Context(), tc.current); got != tc.want || calls != 1 {
			t.Fatalf("build %q: available=%q, want %q; requests=%d", tc.current, got, tc.want, calls)
		}
	}
}

func TestPanelUpdateRequiresStableRelease(t *testing.T) {
	for _, body := range []string{
		`{"tag_name":"v2.0.0","draft":true,"prerelease":false}`, `{"tag_name":"v2.0.0","draft":false,"prerelease":true}`,
		`{"tag_name":"v2.0.0-rc.1","draft":false,"prerelease":false}`, `{"tag_name":"2.0.0","draft":false,"prerelease":false}`,
		`{"tag_name":"v2.0.0"}`, `{"tag_name":"v2.0.0","draft":false,"prerelease":false} invalid`,
		`{"tag_name":"v2.0.0","draft":false,"prerelease":false}` + strings.Repeat(" ", panelReleaseSize),
	} {
		cache := panelReleaseCache{client: &http.Client{Transport: definitionTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		if got := cache.available(t.Context(), "v1.0.0"); got != "" {
			t.Fatalf("unexpected update %q from %.80s", got, body)
		}
	}
}

func TestPanelUpdateSharesRefreshAndCachesFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		release := make(chan struct{})
		cache := panelReleaseCache{client: &http.Client{Transport: definitionTransport(func(r *http.Request) (*http.Response, error) {
			calls++

			switch calls {
			case 1:
				select {
				case <-r.Context().Done():
					return nil, r.Context().Err()
				case <-release:
					return panelReleaseResponse("v2.0.0"), nil
				}
			case 2:
				return nil, errors.New("network unavailable")
			case 3:
				resp := panelReleaseResponse("v3.0.0")
				resp.StatusCode = http.StatusForbidden

				return resp, nil
			default:
				return panelReleaseResponse("v3.0.0"), nil
			}
		})}}
		ctx, cancel := context.WithCancel(t.Context())
		first, second := make(chan string, 1), make(chan string, 1)

		go func() { first <- cache.available(ctx, "v1.0.0") }()

		synctest.Wait()

		go func() { second <- cache.available(t.Context(), "v1.0.0") }()

		synctest.Wait()
		cancel()

		if got := <-first; got != "" {
			t.Fatalf("canceled waiter: %q", got)
		}

		close(release)

		if got := <-second; got != "v2.0.0" || calls != 1 {
			t.Fatalf("shared result=%q, requests=%d", got, calls)
		}

		for i, want := range []string{"v2.0.0", "", "", "v3.0.0"} {
			for range 2 {
				if got := cache.available(t.Context(), "v1.0.0"); got != want || calls != i+1 {
					t.Fatalf("cache interval %d: got=%q want=%q requests=%d", i, got, want, calls)
				}
			}

			time.Sleep(panelReleaseTTL)
		}
	})
}
