package webpush

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPushIdentitySurvivesRestartAndRejectsDamage(t *testing.T) {
	for _, change := range []string{"damaged", "missing", "public permissions", "mismatch"} {
		t.Run(change, func(t *testing.T) {
			state := t.TempDir()

			const subject = "https://campfire.example.org"

			first, err := NewSender(state, subject)
			if err != nil {
				t.Fatal(err)
			}

			next, err := NewSender(state, subject)
			if err != nil || next.PublicKey() != first.PublicKey() {
				t.Fatal("restart did not retain the VAPID identity", err)
			}

			path := filepath.Join(state, "webpush", keyFile)

			switch change {
			case "damaged":
				err = os.WriteFile(path, []byte(`{}`), 0600)
			case "missing":
				err = os.Remove(path)
			case "public permissions":
				err = os.Chmod(path, 0644)
			case "mismatch":
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				// Keep the private key valid but pair it with another public key.
				other, keyErr := NewSender(t.TempDir(), subject)
				if keyErr != nil {
					t.Fatal(keyErr)
				}

				data = []byte(strings.Replace(string(data), first.PublicKey(), other.PublicKey(), 1))
				err = os.WriteFile(path, data, 0600)
			}

			if err != nil {
				t.Fatal(err)
			}

			if _, err := NewSender(state, subject); !errors.Is(err, ErrUnavailable) {
				t.Fatal("broken identity was used or silently replaced", err)
			}
		})
	}
}

func TestPushRequiresConfiguredOperatorHTTPSOrigin(t *testing.T) {
	for _, subject := range []string{"", "http://panel.example.org", "https://localhost", "https://[::1]:9443", "https://127.0.0.1", "https://operator:password@panel.example.org"} {
		if _, err := NewSender(t.TempDir(), subject); !errors.Is(err, ErrUnavailable) {
			t.Errorf("accepted unavailable panel origin: %q", subject)
		}
	}
}
