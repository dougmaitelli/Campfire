package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/service/delivery"
	"campfire/internal/campfire/webpush"
)

type pushSender interface {
	PublicKey() string
	Send(context.Context, webpush.Subscription, int64, time.Time) (webpush.Result, error)
}

// PushService manages browser subscriptions and independently drains the inbox
// outbox. Provider calls never run on the notification publisher's goroutine.
type PushService struct {
	store  *repository.PushRepository
	sender pushSender
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewPushService loads the panel identity without requiring a working browser provider at startup.
func NewPushService(store *repository.PushRepository, stateDir, subject string) *PushService {
	s := &PushService{store: store}
	if !strings.HasPrefix(subject, "https://") {
		return s
	}

	sender, err := webpush.NewSender(stateDir, subject)
	if err == nil {
		s.sender = sender
	} else {
		slog.Warn("browser push disabled", "error", err)
	}

	return s
}

// PublicKey identifies this panel to the browser's push manager.
func (s *PushService) PublicKey() (string, error) {
	if s.sender == nil {
		return "", webpush.ErrUnavailable
	}

	return s.sender.PublicKey(), nil
}

// Subscribe registers a device under the authenticated browser session.
func (s *PushService) Subscribe(ctx context.Context, userID int64, sessionToken string, sub webpush.Subscription) error {
	if s.sender == nil {
		return webpush.ErrUnavailable
	}

	if err := webpush.ValidateSubscription(sub); err != nil {
		return err
	}

	return s.store.Upsert(ctx, userID, tokenHash(sessionToken), sub)
}

// Unsubscribe also works while sending is unavailable, including after a panel URL change.
func (s *PushService) Unsubscribe(ctx context.Context, userID int64, sessionToken, endpoint string) error {
	if len(endpoint) == 0 || len(endpoint) > webpush.MaxEndpointLength {
		return webpush.ErrInvalidSubscription
	}

	return s.store.Disable(ctx, userID, tokenHash(sessionToken), endpoint)
}

// Start begins bounded background delivery if the panel has a usable push identity.
func (s *PushService) Start(ctx context.Context) {
	if s.sender == nil || s.cancel != nil {
		return
	}

	ctx, s.cancel = context.WithCancel(ctx)
	for range 2 {
		s.wg.Go(func() { delivery.RunSlot(ctx, "push", 3*time.Second, s.work) })
	}
}

// Close cancels provider requests and waits for leased work to settle.
func (s *PushService) Close() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}

func (s *PushService) work(ctx context.Context) (bool, error) {
	d, err := s.store.Claim(ctx, time.Now())
	if err != nil || d == nil {
		return false, err
	}

	return true, s.deliver(ctx, d)
}

func (s *PushService) deliver(ctx context.Context, d *repository.PushDelivery) error {
	policy := delivery.Policy{Attempts: notification.PushAttempts, Base: 30 * time.Second, Expires: d.ExpiresAt}

	var invalid bool

	return policy.Dispatch(ctx, d.Attempts, func(ctx context.Context) delivery.Result {
		result, err := s.sender.Send(ctx, d.Subscription, d.NotificationID, d.ExpiresAt)
		out, retire := pushResult(result, err)
		invalid = retire

		return out
	}, func(ctx context.Context, out notification.Outcome) error {
		return s.store.Finish(ctx, d, out.Next, invalid)
	})
}

func pushResult(result webpush.Result, err error) (delivery.Result, bool) {
	if errors.Is(err, webpush.ErrInvalidSubscription) || result.Status == http.StatusNotFound || result.Status == http.StatusGone {
		return delivery.Result{Error: "invalid subscription", Permanent: true}, true
	}

	if err != nil {
		return delivery.Result{Error: "push request failed"}, false
	}

	return delivery.HTTPResult(result.Status, result.RetryAfter, "push"), false
}
