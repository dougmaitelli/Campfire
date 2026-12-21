package webpush

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/notification"
	"campfire/internal/shared/limits"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const testAuth = "authentication16"

func browserSubscription(t *testing.T) (Subscription, *ecdh.PrivateKey) {
	t.Helper()

	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	return Subscription{
		Endpoint: "https://fcm.googleapis.com/fcm/send/capability",
		Keys:     Keys{P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString([]byte(testAuth))},
	}, key
}

func TestPushValidatesEndpointAndKeys(t *testing.T) {
	sub, _ := browserSubscription(t)
	for _, host := range []string{"fcm.googleapis.com", "updates.push.services.mozilla.com", "web.push.apple.com", "wns2-bl2p.notify.windows.com"} {
		sub.Endpoint = "https://" + host + "/dispatch/capability"
		if err := ValidateSubscription(sub); err != nil {
			t.Errorf("rejected provider %s: %v", host, err)
		}
	}

	for _, endpoint := range []string{
		"http://fcm.googleapis.com/fcm/send/secret", "https://evilfcm.googleapis.com/secret", "https://fcm.googleapis.com.example.org/secret",
		"https://notpush.apple.com/secret", "https://a..push.apple.com/secret", "https://push.apple.com.example.org/secret",
		"https://fcm.googleapis.com@127.0.0.1/secret", "https://name:password@fcm.googleapis.com/secret", "https://[::1]/secret",
		"https://fcm.googleapis.com:8443/secret", "https://fcm.googleapis.com:443/secret", "https://fcm.googleapis.com:/secret",
		"https://fcm.googleapis.com", "https://fcm.googleapis.com/secret#fragment", "https://fcm.googleapis.com/" + strings.Repeat("x", 4096),
	} {
		sub.Endpoint = endpoint
		if err := ValidateSubscription(sub); !errors.Is(err, ErrInvalidSubscription) {
			t.Errorf("accepted invalid endpoint: %q", endpoint)
		}
	}

	sub, _ = browserSubscription(t)
	for _, keys := range []Keys{
		{Auth: sub.Keys.Auth, P256dh: base64.RawURLEncoding.EncodeToString(make([]byte, 65))},
		{Auth: sub.Keys.Auth, P256dh: "bad"}, {Auth: "short", P256dh: sub.Keys.P256dh},
		{Auth: strings.Repeat("+", 22), P256dh: sub.Keys.P256dh},
	} {
		sub.Keys = keys
		if err := ValidateSubscription(sub); !errors.Is(err, ErrInvalidSubscription) {
			t.Fatal("accepted invalid browser encryption keys")
		}
	}
}

type pushRoundTrip func(*http.Request) (*http.Response, error)

func (rt pushRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestPushProviderLifetime(t *testing.T) {
	s, err := NewSender(t.TempDir(), "https://panel.example.org")
	if err != nil {
		t.Fatal(err)
	}

	sub, _ := browserSubscription(t)
	calls := 0
	s.client.Transport = pushRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		_ = r.Body.Close()

		if ttl := r.Header.Get("TTL"); ttl != strconv.Itoa(int(notification.DeliveryTTL/time.Second)) {
			t.Fatal("provider can hold a push beyond its lifetime", ttl)
		}

		return &http.Response{StatusCode: http.StatusCreated, Body: http.NoBody, Request: r}, nil
	})

	if _, err := s.Send(t.Context(), sub, 21, time.Now().Add(limits.Day)); err != nil || calls != 1 {
		t.Fatal("expected one bounded push", calls, err)
	}

	if _, err := s.Send(t.Context(), sub, 22, time.Now()); err == nil || calls != 1 {
		t.Fatal("expired push reached the provider", calls, err)
	}
}

func TestPushSendsSignedEncryptedIDAndNeverFollowsRedirect(t *testing.T) {
	s, err := NewSender(t.TempDir(), "https://panel.example.org/panel")
	if err != nil {
		t.Fatal(err)
	}

	sub, receiver := browserSubscription(t)
	calls := 0
	s.client.Transport = pushRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++

		if r.Method != http.MethodPost || r.URL.String() != sub.Endpoint || r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("Topic") != "campfire-21" {
			t.Fatal("wrong push destination, method, encoding, or topic")
		}

		ttl, err := strconv.Atoi(r.Header.Get("TTL"))
		if err != nil || ttl <= 0 || ttl > 300 {
			t.Fatal("invalid push lifetime", ttl)
		}

		token, key, ok := strings.Cut(strings.TrimPrefix(r.Header.Get("Authorization"), "vapid t="), ", k=")
		if !ok || key != s.PublicKey() {
			t.Fatal("request was not signed by this panel identity")
		}

		keyBytes, err := base64.RawURLEncoding.DecodeString(key)
		if err != nil {
			t.Fatal(err)
		}

		public, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), keyBytes)
		if err != nil {
			t.Fatal(err)
		}

		signed, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.ES256})
		if err != nil {
			t.Fatal(err)
		}

		var claims jwt.Claims
		if err := signed.Claims(public, &claims); err != nil || !claims.Audience.Contains("https://fcm.googleapis.com") || claims.Subject != "https://panel.example.org" || claims.Expiry == nil || time.Until(claims.Expiry.Time()) > limits.Day || time.Until(claims.Expiry.Time()) <= 0 {
			t.Fatal("invalid VAPID signature or claims", err)
		}

		body, err := io.ReadAll(r.Body)
		_ = r.Body.Close()

		if err != nil || len(body) < 103 || len(body) > 4096 || body[20] != 65 {
			t.Fatal("invalid encrypted record", err)
		}

		if got := decryptPush(t, receiver, body); string(got) != `{"id":21}` {
			t.Fatalf("unexpected lock-screen payload: %q", got)
		}

		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"https://127.0.0.1/"}}, Body: http.NoBody, Request: r}, nil
	})

	result, err := s.Send(t.Context(), sub, 21, time.Now().Add(5*time.Minute))
	if err != nil || result.Status != http.StatusTemporaryRedirect || calls != 1 {
		t.Fatalf("redirect not isolated: calls=%d status=%d err=%v", calls, result.Status, err)
	}

	sub.Endpoint = "http://127.0.0.1/corrupt-stored-row"
	if _, err := s.Send(t.Context(), sub, 21, time.Now().Add(time.Minute)); !errors.Is(err, ErrInvalidSubscription) || calls != 1 {
		t.Fatal("invalid stored address reached the network")
	}
}

// Decrypt as a browser (RFC 8291), independent of the sending library.
func decryptPush(t *testing.T, receiver *ecdh.PrivateKey, body []byte) []byte {
	t.Helper()

	sender, err := ecdh.P256().NewPublicKey(body[21:86])
	if err != nil {
		t.Fatal(err)
	}

	shared, err := receiver.ECDH(sender)
	if err != nil {
		t.Fatal(err)
	}

	derive := func(secret, salt []byte, info string, n int) []byte {
		key, err := hkdf.Key(sha256.New, secret, salt, info, n)
		if err != nil {
			t.Fatal(err)
		}

		return key
	}
	ikm := derive(shared, []byte(testAuth), "WebPush: info\x00"+string(receiver.PublicKey().Bytes())+string(sender.Bytes()), 32)

	block, err := aes.NewCipher(derive(ikm, body[:16], "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		t.Fatal(err)
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}

	plaintext, err := gcm.Open(nil, derive(ikm, body[:16], "Content-Encoding: nonce\x00", 12), body[86:], nil)
	if err != nil {
		t.Fatal(err)
	}

	plaintext = bytes.TrimRight(plaintext, "\x00")
	if len(plaintext) == 0 || plaintext[len(plaintext)-1] != 2 {
		t.Fatal("missing final encrypted record delimiter")
	}

	return plaintext[:len(plaintext)-1]
}
