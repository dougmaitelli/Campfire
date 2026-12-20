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
		s.wg.Go(func() { s.work(ctx) })
	}
}

// Close cancels provider requests and waits for leased work to settle.
func (s *PushService) Close() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}

func (s *PushService) work(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for ctx.Err() == nil {
		d, err := s.store.Claim(ctx, time.Now())
		if err == nil && d != nil {
			err = s.deliver(ctx, d)
			if err == nil {
				continue
			}
		}

		if err != nil && ctx.Err() == nil {
			// Never log a DB error that may contain a capability or key.
			slog.Error("could not process browser push queue")
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *PushService) deliver(ctx context.Context, d *repository.PushDelivery) error {
	result, sendErr := s.sender.Send(ctx, d.Subscription, d.NotificationID, d.ExpiresAt)
	retry, invalid := pushOutcome(d, result, sendErr, time.Now())

	// Shutdown cancels HTTP immediately, but still settle this exact lease
	// before closing the database. A lost response can repeat the same ID.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()

	return s.store.Finish(finish, d, retry, invalid)
}

func pushOutcome(d *repository.PushDelivery, result webpush.Result, err error, now time.Time) (retry time.Time, invalid bool) {
	if errors.Is(err, webpush.ErrInvalidSubscription) || result.Status == http.StatusNotFound || result.Status == http.StatusGone {
		return time.Time{}, true
	}

	if err == nil && result.Status != http.StatusRequestTimeout && result.Status != http.StatusTooManyRequests && result.Status < 500 {
		// Accepted or permanently rejected request; keep the device. In
		// particular, authorization/configuration failures do not unregister it.
		return time.Time{}, false
	}

	delay := 30 * time.Second * (1 << min(max(d.Attempts-1, 0), 7))

	retry = now.Add(delay)
	if result.RetryAfter.After(retry) {
		retry = result.RetryAfter
	}

	if !retry.Before(d.ExpiresAt) {
		return time.Time{}, false
	}

	return retry, false
}
