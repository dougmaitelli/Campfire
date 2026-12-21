package integrations

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"campfire/internal/campfire/database/repository"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
)

// CardSource supplies current public data independently of any provider.
type CardSource interface {
	IntegrationCard(context.Context, string, core.CardSettings) (core.LiveCard, error)
}

// CardProvider owns provider access and external singleton-message operations.
// Check enforces publishing permissions; reads and deletion use their native
// permissions so losing Send Messages does not prevent receipt recovery/cleanup.
type CardProvider interface {
	Fingerprint(core.LiveCard) string
	Check(context.Context, repository.IntegrationClaim) error
	CreateCard(context.Context, repository.CardClaim, core.LiveCard) (string, error)
	FindCard(context.Context, repository.CardClaim) (string, error)
	CardExists(context.Context, repository.CardClaim) (bool, error)
	EditCard(context.Context, repository.CardClaim, core.LiveCard) (bool, error)
	DeleteCard(context.Context, repository.CardClaim) error
}

// CardWorker maintains singleton messages, separately from event delivery.
type CardWorker struct {
	Store     *repository.IntegrationRepository
	Source    CardSource
	Page      func(context.Context, string) (core.LiveCard, error)
	Providers map[string]CardProvider
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

// Start runs independent destinations with a bounded number of active workers.
func (w *CardWorker) Start(ctx context.Context) {
	ctx, w.cancel = context.WithCancel(ctx)
	w.wg.Go(func() {
		slots := make(chan struct{}, 4)

		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()

		for {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}

			claim, err := w.Store.ClaimCard(ctx, time.Now())
			if err != nil || claim == nil {
				<-slots

				if err != nil && ctx.Err() == nil {
					slog.Error("reconcile integration card", "error", err)
				}

				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}

				continue
			}

			w.wg.Go(func() {
				defer func() { <-slots }()

				if err := w.reconcile(ctx, *claim); err != nil && ctx.Err() == nil {
					slog.Error("reconcile integration card", "error", err)
				}
			})
		}
	})
}

// Close cancels HTTP and waits for durable outcome persistence.
func (w *CardWorker) Close() {
	if w.cancel != nil {
		w.cancel()
		w.wg.Wait()
	}
}

// RunOnce processes at most one due binding without starting background workers.
func (w *CardWorker) RunOnce(ctx context.Context) error {
	claim, err := w.Store.ClaimCard(ctx, time.Now())
	if err != nil || claim == nil {
		return err
	}

	return w.reconcile(ctx, *claim)
}

func cardHash(content any) string {
	payload, _ := json.Marshal(content)
	digest := sha256.Sum256(payload)

	return hex.EncodeToString(digest[:])
}

func cardFailure(err error) *core.DeliveryFailure {
	var failure *core.DeliveryFailure
	if errors.As(err, &failure) {
		return failure
	}

	return &core.DeliveryFailure{Message: "The live card could not be updated. Check the integration connection."}
}

// reconcile coalesces updates to five seconds and checks quiet messages every
// minute. An uncertain creation can only find/adopt its existing receipt.
func (w *CardWorker) reconcile(ctx context.Context, claim repository.CardClaim) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	now := time.Now()
	work, ref := claim.Work, claim.Binding.StatusMessage
	active := claim.Binding.Enabled && claim.Connection.Enabled && claim.Binding.Card.Enabled
	out := notification.Outcome{State: core.CardReady, Next: now.Add(5 * time.Second)}
	provider := w.Providers[claim.Connection.Provider]
	creating := false

	err := func() error {
		if provider == nil {
			return &core.DeliveryFailure{Message: "This integration provider is not available.", Permanent: true}
		}

		if work.Creating {
			id, err := provider.FindCard(ctx, claim)
			if err != nil {
				return err
			}

			if id == "" {
				return &core.DeliveryFailure{Message: "The provider may have accepted this card, but its receipt could not be confirmed. Automatic creation is paused to avoid duplicates. Check the card to search again.", Permanent: true, Uncertain: true}
			}

			ref = core.MessageReference{DestinationID: claim.DestinationID, ID: id}
			work.Creating, work.CheckedAt, work.Hash = false, now.Unix(), ""

			return nil
		}

		if ref.ID != "" && (!active || ref.DestinationID != claim.Binding.DestinationID) {
			if err := w.Store.CheckCardMutation(ctx, claim, true); err != nil {
				return err
			}

			if err := provider.DeleteCard(ctx, claim); err != nil {
				return err
			}

			ref, work = core.MessageReference{}, core.CardWork{Version: 1}

			if !active {
				out.Next = time.Time{}
			}

			return nil
		}

		if !active {
			out.Next = time.Time{}
			return nil
		}

		card, err := w.content(ctx, claim.Binding)
		if err != nil {
			return err
		}

		fingerprint := provider.Fingerprint(card)
		if ref.ID != "" && work.Hash == fingerprint && now.Unix()-work.CheckedAt < 60 {
			return nil
		}

		if err := provider.Check(ctx, claim.IntegrationClaim); err != nil {
			return err
		}

		// Permission checks can take time. Rebuild from current observations before
		// a mutation rather than publishing a snapshot that expired during HTTP.
		card, err = w.content(ctx, claim.Binding)
		if err != nil {
			return err
		}

		fingerprint = provider.Fingerprint(card)

		if ref.ID == "" {
			if err := w.Store.BeginCardCreate(ctx, &claim, now); err != nil {
				return err
			}

			work, creating = claim.Work, true

			id, err := provider.CreateCard(ctx, claim, card)
			if err != nil {
				return err
			}

			if id == "" {
				return &core.DeliveryFailure{Message: "The provider returned no card receipt. Delivery will be checked before creating another card.", Uncertain: true}
			}

			ref = core.MessageReference{DestinationID: claim.DestinationID, ID: id}
			work.Creating, work.Hash, work.CheckedAt = false, fingerprint, now.Unix()

			return nil
		}

		if err := w.Store.CheckCardMutation(ctx, claim, false); err != nil {
			return err
		}

		var found bool
		if work.Hash != fingerprint {
			found, err = provider.EditCard(ctx, claim, card)
		} else {
			found, err = provider.CardExists(ctx, claim)
		}

		if err != nil {
			return err
		}

		if !found {
			ref, work = core.MessageReference{}, core.CardWork{Version: 1}
			return nil
		}

		work.Hash, work.CheckedAt = fingerprint, now.Unix()

		return nil
	}()
	if err != nil {
		failure := cardFailure(err)

		out.Error = failure.Message
		if creating && !failure.Uncertain {
			work.Creating = false
		}

		out.At = time.Now()
		delay := max(5*time.Second*time.Duration(1<<min(claim.Attempts-1, 9)), failure.RetryAfter)
		out.Next = providerCooldown(out.At, delay)

		if failure.RetryAfter > 0 {
			out.CooldownUntil = providerCooldown(out.At, failure.RetryAfter)

			out.State = core.MessageRateLimited
			if failure.Global {
				out.State = core.MessageGlobalLimited
				if work.Creating {
					out.State = core.MessageGlobalUncertain
				}
			}
		}

		if failure.Blocked {
			out.State = core.MessageDestinationBlocked
			if failure.Global {
				out.State = core.MessageCredentialsBlocked
			}
		}

		if failure.Permanent || (claim.Attempts >= core.DeliveryAttempts && failure.RetryAfter == 0) {
			out.Next = time.Time{}

			if !core.FailedMessage(out.State) {
				out.State = notification.DeliveryFailed
			}
		}
	}

	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()

	return w.Store.FinishCard(finish, claim, work, ref, out)
}

func (w *CardWorker) content(ctx context.Context, binding core.Binding) (core.LiveCard, error) {
	if binding.StatusPageID != "" {
		if w.Page == nil {
			return core.LiveCard{}, errors.New("status page source unavailable")
		}

		return w.Page(ctx, binding.StatusPageID)
	}

	if w.Source == nil {
		return core.LiveCard{}, errors.New("server card source unavailable")
	}

	return w.Source.IntegrationCard(ctx, binding.ServerID, binding.Card)
}
