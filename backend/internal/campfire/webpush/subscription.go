// Package webpush validates browser subscriptions and sends encrypted notifications.
package webpush

import (
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"

	push "github.com/ergochat/webpush-go/v2"
)

// MaxEndpointLength bounds the capability URL accepted on registration or removal.
const MaxEndpointLength = 4096

// Subscription is the subset of PushSubscription.toJSON() needed for delivery.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     Keys   `json:"keys"`
}

// Keys are the browser's public encryption key and authentication secret.
type Keys struct {
	P256dh string `json:"p256dh"`
	Auth   string `json:"auth"`
}

// Errors deliberately omit capability URLs, subscription secrets, and key paths.
var (
	ErrInvalidSubscription = errors.New("invalid browser push subscription")
	ErrUnavailable         = errors.New("browser push is unavailable; check the panel HTTPS URL and private state directory")
)

// ValidateSubscription is also enforced by the transport immediately before send.
func ValidateSubscription(sub Subscription) error {
	_, err := sub.decode()
	return err
}

func (sub Subscription) decode() (push.Subscription, error) {
	if len(sub.Endpoint) > MaxEndpointLength || strings.ContainsAny(sub.Endpoint, "#\\ \t\r\n") {
		return push.Subscription{}, ErrInvalidSubscription
	}

	u, err := url.Parse(sub.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() || u.Path == "" || u.Path == "/" || !providerHost(u.Host) {
		return push.Subscription{}, ErrInvalidSubscription
	}

	var (
		keys  push.Keys
		point [65]byte
	)
	if !decodeKey(keys.Auth[:], sub.Keys.Auth) || !decodeKey(point[:], sub.Keys.P256dh) {
		return push.Subscription{}, ErrInvalidSubscription
	}

	keys.P256dh, err = ecdh.P256().NewPublicKey(point[:])
	if err != nil {
		return push.Subscription{}, ErrInvalidSubscription
	}

	return push.Subscription{Endpoint: sub.Endpoint, Keys: keys}, nil
}

// Browsers serialize exactly 16 auth bytes and a 65-byte uncompressed P-256
// point using unpadded base64url. Reject whitespace and alternate alphabets.
func decodeKey(dst []byte, s string) bool {
	encoding := base64.RawURLEncoding.Strict()
	if len(s) != encoding.EncodedLen(len(dst)) {
		return false
	}

	n, err := encoding.Decode(dst, []byte(s))

	return err == nil && n == len(dst)
}

func providerHost(host string) bool {
	host = strings.ToLower(host)
	if host == "fcm.googleapis.com" {
		return true
	}

	if len(host) > 253 {
		return false
	}

	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}

		for i := range len(label) {
			c := label[i]
			if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
				continue
			}

			return false
		}
	}

	for _, domain := range [...]string{"push.services.mozilla.com", "push.apple.com", "notify.windows.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}

	return false
}
