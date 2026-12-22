package service

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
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

	client := &http.Client{Transport: definitionTransport(func(r *http.Request) (*http.Response, error) {
		calls++

		if r.Method != http.MethodGet || r.URL.String() != "https://api.github.com/repos/dougmaitelli/Campfire/releases/latest" {
			t.Errorf("unexpected release request: %s %s", r.Method, r.URL)
		}

		return panelReleaseResponse("v1.10.0"), nil
	})}
	check := func(current string) string {
		t.Helper()

		s := PanelUpdateService{client: client, current: current}
		if err := s.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}

		return s.AvailableVersion()
	}

	for _, current := range []string{"dev", "dev-123abcd", "unknown", "", "1.2.3", "v1.2.3+build", "v1.2.3-rc.01", "v1.2.3-a..b", "v" + strings.Repeat("1", 60) + ".0.0"} {
		if got := check(current); got != "" || calls != 0 {
			t.Fatalf("untagged build %q: available=%q, requests=%d", current, got, calls)
		}
	}

	for _, tc := range []struct{ current, want string }{
		{"v1.9.12", "v1.10.0"}, {"v1.10.0-rc.1", "v1.10.0"}, {"v1.10.0", ""}, {"v1.11.0", ""}, {"v2.0.0-beta.1", ""},
	} {
		calls = 0

		if got := check(tc.current); got != tc.want || calls != 1 {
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
		client := &http.Client{Transport: definitionTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		s := PanelUpdateService{client: client, current: "v1.0.0"}
		_ = s.Sweep(t.Context())

		if got := s.AvailableVersion(); got != "" {
			t.Fatalf("unexpected update %q from %.80s", got, body)
		}
	}
}

func TestPanelUpdateSchedulerRefreshesHourlyAfterSuccessAndFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32

		client := &http.Client{Transport: definitionTransport(func(*http.Request) (*http.Response, error) {
			switch calls.Add(1) {
			case 1:
				return panelReleaseResponse("v2.0.0"), nil
			case 2:
				return nil, errors.New("network unavailable")
			case 3:
				resp := panelReleaseResponse("v3.0.0")
				resp.StatusCode = http.StatusForbidden

				return resp, nil
			default:
				return panelReleaseResponse("v3.0.0"), nil
			}
		})}
		s := &PanelUpdateService{client: client, current: "v1.0.0"}
		scheduler := NewUpdateScheduler(s)

		scheduler.Start(t.Context())
		defer scheduler.Close()

		for i, want := range []string{"v2.0.0", "", "", "v3.0.0"} {
			synctest.Wait()

			if got := s.AvailableVersion(); got != want || int(calls.Load()) != i+1 {
				t.Fatalf("hour %d: got=%q want=%q requests=%d", i, got, want, calls.Load())
			}

			time.Sleep(59 * time.Minute)

			if got := s.AvailableVersion(); got != want || int(calls.Load()) != i+1 {
				t.Fatalf("early refresh: got=%q requests=%d", got, calls.Load())
			}

			time.Sleep(time.Minute)
		}
	})
}

func TestPanelUpdateStatusDoesNotWaitForRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})

		client := &http.Client{Transport: definitionTransport(func(r *http.Request) (*http.Response, error) {
			close(started)

			<-r.Context().Done()

			return nil, r.Context().Err()
		})}
		s := &PanelUpdateService{client: client, current: "v1.0.0", available: "v1.1.0"}
		scheduler := NewUpdateScheduler(s)
		start := time.Now()

		scheduler.Start(t.Context())
		<-started

		if got := s.AvailableVersion(); got != "v1.1.0" {
			t.Fatalf("lost previous result during refresh: %q", got)
		}

		scheduler.Close()

		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("status read or shutdown waited for the network timeout: %v", elapsed)
		}
	})
}
