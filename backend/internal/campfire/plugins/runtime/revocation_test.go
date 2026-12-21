package runtime

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"testing"

	"campfire/internal/campfire/plugins"
)

func TestSandboxRevokedCapabilityOverridesGuest(t *testing.T) {
	for _, result := range []byte{0, 1, 2} {
		// Discard the host result and report success, failure or retry.
		after := []byte{0x1a, 0x41, result}
		storage := func(name string) []byte {
			return testGuest{imports: []string{name}, data: []byte("storage.x"), code: append([]byte{
				0x41, 0, 0x41, 9, 0x41, 16, 0x41, 1, 0x10, 0,
			}, after...)}.module()
		}

		for _, tc := range []struct {
			name   string
			module []byte
		}{
			{"get", storage("read")},
			{"put", storage("put")},
			{"http", httpGuest(httpPost, guestURL, "", nil, 0, after...)},
		} {
			for _, revoked := range []error{plugins.ErrConflict, plugins.ErrNotFound} {
				s := httpSandbox(t)
				s.Manifest.Permissions = append(s.Manifest.Permissions, plugins.PermissionStorage)
				cause := fmt.Errorf("private detail: %w", revoked)
				s.BeforeSend = func() error { return cause }
				s.Get = func(string) ([]byte, error) { return nil, cause }
				s.Put = func(string, []byte) error { return cause }
				s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
					t.Error("sent after revocation")
					return nil, ErrFailed
				}

				if got := s.run(t.Context(), tc.module, true); !errors.Is(got, revoked) || got.Error() != revoked.Error() {
					t.Fatalf("%s, guest result %d: got %v, want sanitized %v", tc.name, result, got, revoked)
				}
			}
		}
	}
}

func TestSandboxStorageRejectionRemainsGuestRecoverable(t *testing.T) {
	// A quota rejection is a normal ABI error, not a revoked grant. Return
	// retry only if put reported -1 (i32.eq followed by addition).
	module := testGuest{imports: []string{"put"}, data: []byte("xy"), code: []byte{
		0x41, 0, 0x41, 1, 0x41, 1, 0x41, 1, 0x10, 0,
		0x41, 0x7f, 0x46, 0x41, 1, 0x6a,
	}}.module()
	in := runtimeInvocation()
	in.Manifest.Permissions = append(in.Manifest.Permissions, plugins.PermissionStorage)
	in.Put = func(string, []byte) error { return plugins.ErrInvalid }

	if got := Execute(t.Context(), module, in); !errors.Is(got, ErrRetry) {
		t.Fatalf("guest could not handle quota rejection: %v", got)
	}
}

func TestSandboxNoReplayAfterStorageWrite(t *testing.T) {
	module := testGuest{imports: []string{"put"}, data: []byte("xy"), code: []byte{
		0x41, 0, 0x41, 1, 0x41, 1, 0x41, 1, 0x10, 0, 0x1a, 0x41, 2,
	}}.module()
	in := runtimeInvocation()
	in.Manifest.Permissions = append(in.Manifest.Permissions, plugins.PermissionStorage)
	in.Put = func(string, []byte) error { return nil }

	if got := Execute(t.Context(), module, in); !errors.Is(got, ErrUnsafeRetry) {
		t.Fatalf("successful write allowed replay: %v", got)
	}
}

func TestSandboxRevocationAfterSend(t *testing.T) {
	// Ignore both the HTTP response and a denied storage write, then return success.
	module := testGuest{imports: []string{"http", "put"}, data: []byte(guestURL), code: []byte{
		0x41, httpGet, 0x41, 0, 0x41, byte(len(guestURL)), 0x41, 0, 0x41, 0, 0x41, 0, 0x41, 0, 0x41, 0, 0x10, 0, 0x1a,
		0x41, 0, 0x41, 1, 0x41, 1, 0x41, 1, 0x10, 1, 0x1a, 0x41, 0,
	}}.module()

	for _, tc := range []struct {
		status int
		putErr error
		want   error
	}{
		{200, plugins.ErrConflict, plugins.ErrConflict},
		{400, plugins.ErrConflict, ErrFailed},
		{429, plugins.ErrConflict, ErrRetry},
		{500, plugins.ErrConflict, ErrRetry},
		{200, plugins.ErrStorageCommitUnknown, ErrUnsafeRetry},
		{400, plugins.ErrStorageCommitUnknown, ErrUnsafeRetry},
		{429, plugins.ErrStorageCommitUnknown, ErrUnsafeRetry},
		{500, plugins.ErrStorageCommitUnknown, ErrUnsafeRetry},
	} {
		s := httpSandbox(t)
		s.Manifest.Permissions = append(s.Manifest.Permissions, plugins.PermissionStorage)
		s.network.send = func(*http.Request, []netip.Addr) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: http.NoBody}, nil
		}
		denied := false
		s.Put = func(string, []byte) error {
			denied = true
			return tc.putErr
		}

		if got := s.run(t.Context(), module, true); !denied || !errors.Is(got, tc.want) {
			t.Fatalf("HTTP %d, denied %t: got %v, want %v", tc.status, denied, got, tc.want)
		}
	}
}
