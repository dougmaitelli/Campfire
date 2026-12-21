package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"campfire/internal/campfire/database/repository"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/serverevents"
	"campfire/internal/campfire/service/delivery"
)

// MessageProvider owns authorization, rendering, sending, and receipt recovery.
// Other providers can use the same durable queue without Discord dependencies.
type MessageProvider interface {
	Check(context.Context, repository.IntegrationClaim) error
	Send(context.Context, repository.IntegrationClaim) (string, error)
	Find(context.Context, repository.IntegrationClaim) (string, error)
}

// DeliveryWorker runs independent slots over a shared durable queue.
type DeliveryWorker struct {
	Store      *repository.IntegrationRepository
	Providers  map[string]MessageProvider
	HistoryAge time.Duration
	cancel     context.CancelFunc
	wg         sync.WaitGroup
}

// Start runs bounded slots; provider registration is immutable after startup.
func (w *DeliveryWorker) Start(ctx context.Context) {
	ctx, w.cancel = context.WithCancel(ctx)

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()

		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()

		for {
			if err := w.Store.PruneMessageHistory(ctx, time.Now(), w.HistoryAge); err != nil && ctx.Err() == nil {
				slog.Error("prune integration notification history", "error", err)
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	for range 4 {
		w.wg.Go(func() {
			delivery.RunSlot(ctx, "integrations", time.Second, func(ctx context.Context) (bool, error) {
				claim, err := w.Store.ClaimMessage(ctx, time.Now())
				if err != nil || claim == nil {
					return false, err
				}

				return true, w.deliver(ctx, *claim)
			})
		})
	}
}

// Close cancels HTTP work and waits for outcome persistence before database close.
func (w *DeliveryWorker) Close() {
	if w.cancel != nil {
		w.cancel()
		w.wg.Wait()
	}
}

// RunOnce claims at most four distinct destinations; a slow channel does not
// serialize unrelated channels. Provider calls never hold database write locks.
func (w *DeliveryWorker) RunOnce(ctx context.Context) error {
	var claims []*repository.IntegrationClaim

	for range 4 {
		claim, err := w.Store.ClaimMessage(ctx, time.Now())
		if err != nil {
			return err
		}

		if claim == nil {
			break
		}

		claims = append(claims, claim)
	}

	results := make(chan error, len(claims))

	var workers sync.WaitGroup
	for _, claim := range claims {
		workers.Go(func() { results <- w.deliver(ctx, *claim) })
	}

	workers.Wait()
	close(results)

	var result error
	for err := range results {
		result = errors.Join(result, err)
	}

	return result
}

func deliveryFailure(err error) *core.DeliveryFailure {
	var failure *core.DeliveryFailure
	if errors.As(err, &failure) {
		return failure
	}

	return &core.DeliveryFailure{Message: "The notification could not be delivered. Check the integration connection."}
}

// Durable gates use Unix seconds and must not reopen before the provider allows.
func providerCooldown(now time.Time, delay time.Duration) time.Time {
	if delay <= 0 {
		return time.Time{}
	}

	until := now.Add(delay)
	if until.Nanosecond() != 0 {
		until = until.Truncate(time.Second).Add(time.Second)
	}

	return until
}

func (w *DeliveryWorker) deliver(ctx context.Context, claim repository.IntegrationClaim) error {
	expires := notification.DeliveryDeadline(claim.CreatedAt)

	var (
		receipt string
		failure *core.DeliveryFailure
	)

	return delivery.Dispatch(ctx, claim.Attempts, expires, func(ctx context.Context) delivery.Result {
		id, err := w.sendOrCheck(ctx, claim)
		if err == nil && id != "" {
			receipt = id
			return delivery.Result{}
		}

		if err == nil {
			err = &core.DeliveryFailure{Message: "Waiting for a delivery receipt.", Uncertain: true}
		}

		failure = deliveryFailure(err)

		// A pause is permanent only if its settings are still current at
		// settlement. Compute a normal retry in case they changed during HTTP.
		permanent := failure.Permanent && (!failure.Blocked || claim.Reconcile || failure.Uncertain)

		return delivery.Result{Error: failure.Message, Permanent: permanent, RetryAt: providerCooldown(time.Now(), failure.RetryAfter)}
	}, func(ctx context.Context, out notification.Outcome) error {
		if failure != nil {
			applyProviderFailure(&out, failure, claim.Reconcile)
		}

		return w.Store.FinishMessage(ctx, claim, receipt, out)
	})
}

func (w *DeliveryWorker) sendOrCheck(ctx context.Context, claim repository.IntegrationClaim) (string, error) {
	provider := w.Providers[claim.Connection.Provider]
	if provider == nil {
		return "", &core.DeliveryFailure{Message: "This integration provider is not available.", Permanent: true}
	}

	if err := provider.Check(ctx, claim); err != nil {
		return "", err
	}

	if claim.Reconcile {
		return provider.Find(ctx, claim)
	}

	if err := w.Store.BeginMessageSend(ctx, claim); err != nil {
		return "", err
	}

	return provider.Send(ctx, claim)
}

// Report rate limits even on the last attempt. FinishMessage records the gate
// separately from the terminal outcome, including for receipt-only checks.
func applyProviderFailure(out *notification.Outcome, failure *core.DeliveryFailure, checking bool) {
	checking = checking || failure.Uncertain
	if failure.Blocked && !checking {
		out.State = core.MessageDestinationBlocked
		if failure.Global {
			out.State = core.MessageCredentialsBlocked
		}

		return
	}

	if checking {
		out.State = core.MessageUncertain
		if failure.RetryAfter > 0 {
			out.State = core.MessageLocalUncertain
			if failure.Global {
				out.State = core.MessageGlobalUncertain
			}
		}
	} else if failure.RetryAfter > 0 {
		out.State = core.MessageRateLimited
		if failure.Global {
			out.State = core.MessageGlobalLimited
		}
	}
}

func readDeliveryEvent(claim repository.IntegrationClaim) (serverevents.Event, error) {
	var event serverevents.Event
	if json.Unmarshal(claim.Payload, &event) != nil || event.Validate() != nil {
		return event, &core.DeliveryFailure{Message: "The saved notification payload is invalid.", Permanent: true}
	}

	return event, nil
}
