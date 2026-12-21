// Package delivery runs isolated queue slots and settles notification attempts.
package delivery

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"campfire/internal/campfire/notification"
)

// RunSlot drains one queue without letting a slow provider occupy other slots.
func RunSlot(ctx context.Context, queue string, interval time.Duration, work func(context.Context) (bool, error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for ctx.Err() == nil {
		claimed, err := work(ctx)
		if err == nil && claimed {
			continue
		}

		if err != nil && ctx.Err() == nil {
			// Database errors may contain device identifiers or credentials.
			slog.Error("delivery worker failed", "queue", queue)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

const retryBase = 30 * time.Second

// Result carries only sanitized provider failures. A zero result is acceptance.
type Result struct {
	Error     string
	Permanent bool
	RetryAt   time.Time
}

// HTTPResult classifies providers whose success receipt is a 2xx response.
func HTTPResult(status int, retryAt time.Time, provider string) Result {
	if status >= 200 && status < 300 {
		return Result{}
	}

	return Result{
		Error:     fmt.Sprintf("%s returned HTTP %d", provider, status),
		Permanent: status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests,
		RetryAt:   retryAt,
	}
}

// Dispatch executes one send or receipt check outside the queue transaction.
// Shutdown interrupts the provider, but the lease owner still settles its result.
func Dispatch(ctx context.Context, attempt int, expires time.Time, send func(context.Context) Result, finish func(context.Context, notification.Outcome) error) error {
	now := time.Now()
	out := notification.Outcome{At: now, State: notification.DeliveryFailed, Error: notification.ExpiredMessage, Skipped: true}

	// A batch can age out between claim and dispatch.
	if now.Before(expires) && attempt <= notification.DeliveryAttempts {
		deadline := now.Add(time.Minute)
		if expires.Before(deadline) {
			deadline = expires
		}

		request, cancel := context.WithDeadline(ctx, deadline)
		result := send(request)

		cancel()

		out = outcome(attempt, result, time.Now(), expires)
	}

	settle, stop := context.WithTimeout(context.WithoutCancel(ctx), notification.SettlementTimeout)
	defer stop()

	return finish(settle, out)
}

func outcome(attempt int, result Result, now, expires time.Time) notification.Outcome {
	out := notification.Outcome{At: now, State: notification.DeliveryDelivered, Error: result.Error}
	if result.Error == "" {
		return out
	}

	out.State, out.CooldownUntil = notification.DeliveryFailed, result.RetryAt

	if result.Permanent || attempt >= notification.DeliveryAttempts {
		return out
	}

	next := now.Add(retryBase << (attempt - 1))
	if result.RetryAt.After(next) {
		next = result.RetryAt
	}

	// All durable queues store Unix seconds. Never round a cooldown down.
	if next.Nanosecond() != 0 {
		next = next.Truncate(time.Second).Add(time.Second)
	}

	// A retry that cannot fit is not the same as an expired delivery.
	// Keep the sanitized provider diagnostic for operators.
	if next.Before(expires) {
		out.State, out.Next = notification.DeliveryPending, next
	}

	return out
}
