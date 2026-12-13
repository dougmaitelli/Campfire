package webpush

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	push "github.com/ergochat/webpush-go/v2"
)

// Sender signs each request using the installation's persistent identity.
type Sender struct {
	keys    *push.VAPIDKeys
	subject string
	client  *http.Client
}

// NewSender accepts the operator's configured HTTPS panel URL, never a Host or
// Origin request header. Only the origin is exposed to a provider as contact.
func NewSender(stateDir, panelURL string) (*Sender, error) {
	u, err := url.Parse(panelURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrUnavailable
	}

	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host).IsLoopback() || net.ParseIP(host).IsUnspecified() {
		return nil, ErrUnavailable
	}

	keys, err := loadKeys(stateDir)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	return &Sender{keys: keys, subject: "https://" + u.Host, client: client}, nil
}

// PublicKey is the applicationServerKey used to create a browser subscription.
func (s *Sender) PublicKey() string { return s.keys.PublicKeyString() }

// Result exposes delivery status and retry guidance, not the provider's response body.
type Result struct {
	Status     int
	RetryAfter time.Time
}

// Send encrypts only an inbox notification ID. The worker displays local,
// generic lock-screen text and opens the authenticated inbox on a user click.
func (s *Sender) Send(ctx context.Context, sub Subscription, id int64, expires time.Time) (Result, error) {
	decoded, err := sub.decode()
	if err != nil {
		return Result{}, err
	}

	ctx, cancel := context.WithDeadline(ctx, expires)
	defer cancel()

	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	payload := strconv.AppendInt([]byte(`{"id":`), id, 10)
	payload = append(payload, '}')

	response, err := push.SendNotification(ctx, payload, &decoded, &push.Options{
		HTTPClient: s.client, Subscriber: s.subject, VAPIDKeys: s.keys,
		RecordSize: 256, TTL: int(min(time.Until(expires), 24*time.Hour) / time.Second),
		Topic: "campfire-" + strconv.FormatInt(id, 10),
	})
	if err != nil {
		// HTTP errors can include the full bearer-capability endpoint.
		return Result{}, errors.New("push provider request failed")
	}

	defer func() { _ = response.Body.Close() }()

	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1024))

	return Result{Status: response.StatusCode, RetryAfter: retryAfter(response.Header.Get("Retry-After"), expires)}, nil
}

func retryAfter(header string, expires time.Time) time.Time {
	if header == "" {
		return time.Time{}
	}

	if seconds, err := strconv.ParseUint(header, 10, 32); err == nil {
		return time.Now().Add(time.Duration(seconds) * time.Second)
	} else if errors.Is(err, strconv.ErrRange) {
		return expires
	}

	stamp, _ := http.ParseTime(header)

	return stamp
}
