package service

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/service/delivery"
	"campfire/internal/campfire/webpush"
	"campfire/internal/shared/limits"
)

type pushTestSender struct {
	sent  []string
	retry time.Time
}

func (*pushTestSender) PublicKey() string { return "test" }
func (s *pushTestSender) Send(_ context.Context, sub webpush.Subscription, _ int64, _ time.Time) (webpush.Result, error) {
	s.sent = append(s.sent, sub.Endpoint)
	switch {
	case strings.HasSuffix(sub.Endpoint, "/gone"):
		return webpush.Result{Status: http.StatusGone}, nil
	case strings.HasSuffix(sub.Endpoint, "/busy"):
		return webpush.Result{Status: http.StatusTooManyRequests, RetryAfter: s.retry}, nil
	default:
		return webpush.Result{Status: http.StatusCreated}, nil
	}
}

func TestPushWorkerIsolatesDeviceFailuresAndRetries(t *testing.T) {
	ctx := t.Context()
	now := time.Now()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	must := func(err error) {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.ORM().Create(&database.User{ID: 1, Username: "owner", RoleID: database.UserRole}).Error)
	must(db.ORM().Create(&database.User{ID: 2, Username: "other", RoleID: database.UserRole}).Error)

	store := repository.NewPushRepository(db.ORM())
	sender := &pushTestSender{retry: now.Add(3 * time.Minute)}
	s := &PushService{store: store, sender: sender}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	must(err)

	keys := webpush.Keys{P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 16))}

	const prefix = "https://web.push.apple.com/"

	for _, token := range []string{"good", "gone", "busy", "other"} {
		user := int64(1)
		if token == "other" {
			user = 2
		}

		must(db.ORM().Create(&database.UserSession{Hash: tokenHash(token), UserID: user, LastSeenAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}).Error)
		must(s.Subscribe(ctx, user, token, webpush.Subscription{Endpoint: prefix + token, Keys: keys}))
	}

	emit := func() int64 {
		t.Helper()

		item := database.Notification{TargetType: "account", TargetID: "1", Title: "personal inbox alert", CreatedAt: now.Unix()}
		must(repository.NewNotificationRepository(db.ORM()).Emit(ctx, &item, false))

		return item.ID
	}
	process := func(stamp time.Time, notificationID int64) {
		t.Helper()

		for {
			d, err := store.Claim(ctx, stamp)
			must(err)

			if d == nil {
				return
			}

			if d.NotificationID != notificationID {
				t.Fatal("stale or unrelated notification delivered")
			}

			must(s.deliver(ctx, d))
		}
	}
	first := emit()
	process(time.Now(), first)
	slices.Sort(sender.sent)

	if !slices.Equal(sender.sent, []string{prefix + "busy", prefix + "gone", prefix + "good"}) {
		t.Fatal("delivery crossed inboxes or one failed device prevented the other deliveries", sender.sent)
	}

	sender.sent = nil
	process(sender.retry.Add(-time.Second), first)

	if len(sender.sent) != 0 {
		t.Fatal("retried before provider's Retry-After")
	}

	d, err := store.Claim(ctx, sender.retry.Add(time.Second))
	must(err)

	if d == nil || d.Subscription.Endpoint != prefix+"busy" || d.Attempts != 2 {
		t.Fatal("expected isolated durable retry")
	}
	// User opts out while their in-flight request is being processed.
	must(s.Unsubscribe(ctx, 1, "busy", prefix+"busy"))
	must(s.deliver(ctx, d))

	sender.sent = nil
	second := emit()
	process(time.Now(), second)

	if !slices.Equal(sender.sent, []string{prefix + "good"}) {
		t.Fatal("expired/disabled devices were revived or a healthy device retired", sender.sent)
	}

	// A pre-upgrade job can still have time left on its stored lifetime when
	// the worker returns from downtime. It must not get even a first send.
	sender.sent = nil
	stale := emit()
	must(db.ORM().Model(&database.PushJob{}).Where("notification_id = ?", stale).Update("expires_at", now.Add(limits.Day).Unix()).Error)
	process(now.Add(notification.DeliveryTTL+time.Minute), stale)

	if len(sender.sent) != 0 {
		t.Fatal("sent a stale notification after downtime")
	}
}

func TestPushRetryPolicy(t *testing.T) {
	synctest.Test(t, testPushRetryPolicy)
}

func testPushRetryPolicy(t *testing.T) {
	now := time.Now()
	expires := now.Add(notification.DeliveryTTL)

	for _, tc := range []struct {
		status     int
		err        error
		retryAfter time.Time
		want       time.Time
		invalid    bool
	}{
		{status: 404, invalid: true}, {status: 410, invalid: true}, {err: webpush.ErrInvalidSubscription, invalid: true},
		{status: 201}, {status: 307}, {status: 401}, {status: 403}, {status: 413},
		{status: 429, retryAfter: now.Add(4 * time.Minute), want: now.Add(4 * time.Minute)},
		{status: 503, retryAfter: now.Add(2 * time.Hour)},
		{status: 408, want: now.Add(2 * time.Minute)}, {status: 500, want: now.Add(2 * time.Minute)},
		{err: errors.New("network failure"), want: now.Add(2 * time.Minute)},
	} {
		result, invalid := pushResult(webpush.Result{Status: tc.status, RetryAfter: tc.retryAfter}, tc.err)

		err := delivery.Dispatch(t.Context(), 3, expires, func(context.Context) delivery.Result { return result }, func(_ context.Context, out notification.Outcome) error {
			if !out.Next.Equal(tc.want) || invalid != tc.invalid || (out.State == notification.DeliveryDelivered) != (tc.status == 201) {
				t.Errorf("outcome for %d (%v): %+v invalid %v", tc.status, tc.err, out, invalid)
			}

			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
