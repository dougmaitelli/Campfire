package delivery

import (
	"context"
	"testing"
	"time"

	"campfire/internal/campfire/notification"
)

func TestDispatchSkipsWorkThatExpiredAfterClaim(t *testing.T) {
	var settled notification.Outcome

	err := Dispatch(t.Context(), 1, time.Now(), func(context.Context) Result {
		t.Fatal("expired notification reached provider")
		return Result{}
	}, func(_ context.Context, out notification.Outcome) error {
		settled = out
		return nil
	})
	if err != nil || !settled.Skipped || settled.State != notification.DeliveryFailed || settled.Error != notification.ExpiredMessage || !settled.Next.IsZero() {
		t.Fatal("expired claim was not settled", settled, err)
	}
}

func TestDispatchDeadlineBoundsSlowProviderAndRetryAfter(t *testing.T) {
	expires := time.Now().Add(45 * time.Second)
	cooldown := expires.Add(time.Minute)

	var settled notification.Outcome

	err := Dispatch(t.Context(), 1, expires, func(ctx context.Context) Result {
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(expires) {
			t.Fatal("request can outlive notification", deadline)
		}

		return Result{Error: "rate limited", RetryAt: cooldown}
	}, func(_ context.Context, out notification.Outcome) error {
		settled = out
		return nil
	})
	if err != nil || settled.Skipped || settled.State != notification.DeliveryFailed || settled.Error != "rate limited" || !settled.Next.IsZero() || !settled.CooldownUntil.Equal(cooldown) {
		t.Fatal("terminal attempt must preserve provider cooldown", settled, err)
	}
}

func TestDeliveryBackoffCannotRoundIntoExpiry(t *testing.T) {
	now := time.Unix(1000, 0)
	expires := now.Add(time.Hour)
	failure := Result{Error: "unavailable"}

	for index, delay := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute} {
		out := outcome(index+1, failure, now, expires)
		if out.State != notification.DeliveryPending || !out.Next.Equal(now.Add(delay)) {
			t.Fatal("unexpected retry schedule", index, out)
		}
	}

	if out := outcome(4, failure, now, expires); out.State != notification.DeliveryFailed || !out.Next.IsZero() {
		t.Fatal("fourth attempt requested a retry", out)
	}

	failure.RetryAt = expires.Add(-time.Millisecond)
	if out := outcome(1, failure, now, expires); out.State != notification.DeliveryFailed || !out.Next.IsZero() {
		t.Fatal("storage rounding scheduled work at expiry", out)
	}
}
