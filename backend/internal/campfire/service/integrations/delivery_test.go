package integrations

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/serverevents"
	fixture "campfire/internal/devfixture/integrations"
)

type fakeMessageProvider struct {
	check func(context.Context, repository.IntegrationClaim) error
	send  func(context.Context, repository.IntegrationClaim) (string, error)
}

func (p *fakeMessageProvider) Check(ctx context.Context, claim repository.IntegrationClaim) error {
	if p.check != nil {
		return p.check(ctx, claim)
	}

	return nil
}
func (p *fakeMessageProvider) Send(ctx context.Context, claim repository.IntegrationClaim) (string, error) {
	if p.send != nil {
		return p.send(ctx, claim)
	}

	return "receipt", nil
}
func (*fakeMessageProvider) Find(context.Context, repository.IntegrationClaim) (string, error) {
	return "receipt", nil
}

func deliveryService(t *testing.T, remote http.Handler) (*database.Database, *DiscordIntegrationService, *repository.IntegrationRepository, string) {
	t.Helper()
	db, _, setup := discordService(t, remote)
	seedIntegrationServers(t, db)

	if _, err := setup.Save(t.Context(), testPrincipal(true), DiscordIntegrationInput{Enabled: true, GuildID: "200", Token: fixture.DiscordToken}); err != nil {
		t.Fatal(err)
	}

	if _, err := setup.saveSingleServerSettings(t.Context(), "first", accessperm.All(), ServerIntegrationInput{Enabled: true, ChannelID: "400", Subscriptions: []serverevents.Subscription{{Category: serverevents.GameEvents}}}); err != nil {
		t.Fatal(err)
	}

	store := repository.NewIntegrationRepository(db.ORM())

	bindings, err := store.ListBindings(t.Context(), "first")
	if err != nil || len(bindings) != 1 {
		t.Fatal(bindings, err)
	}

	return db, setup, store, bindings[0].ID
}

func queueNotification(t *testing.T, db *database.Database, store *repository.IntegrationRepository, bindingID, id string) int64 {
	t.Helper()

	binding, err := store.GetBinding(t.Context(), bindingID)
	if err != nil {
		t.Fatal(err)
	}

	event := serverevents.Event{ID: "game:" + id, ServerID: binding.ServerID, Category: serverevents.GameEvents, Type: "player.joined", Title: "Player joined", OccurredAt: time.Now().Unix(), Data: map[string]any{"player": "Alex"}}
	if err := store.RouteEvent(t.Context(), event, time.Now()); err != nil {
		t.Fatal(err)
	}

	var message database.IntegrationMessage
	if err := db.ORM().Where("binding_id = ? AND event_id = ?", bindingID, event.ID).Take(&message).Error; err != nil {
		t.Fatal(err)
	}

	return message.ID
}

func TestDeliveryWorkerRecoversLostReceiptsWithoutDuplicatePosts(t *testing.T) {
	base := fixture.DiscordHandler()

	var posts atomic.Int64

	db, setup, store, binding := deliveryService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			base.ServeHTTP(httptest.NewRecorder(), r)
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		base.ServeHTTP(w, r)
	}))

	id := queueNotification(t, db, store, binding, "lost-receipt")
	if err := setup.delivery.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	message, err := readIntegrationMessage(t.Context(), db, id)
	if err != nil || message.State != core.MessageUncertain || posts.Load() != 2 {
		t.Fatal(message, err, posts.Load())
	}

	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", id).Update("next_attempt_at", time.Now().Unix()-1).Error; err != nil {
		t.Fatal(err)
	}

	if err := setup.delivery.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	message, err = readIntegrationMessage(t.Context(), db, id)
	if err != nil || message.State != notification.DeliveryDelivered || message.ExternalMessageID == "" || posts.Load() != 2 {
		t.Fatal("recovery reposted or failed", message, err, posts.Load())
	}
}

func TestMissingReceiptFailsAutomaticallyWithoutReposting(t *testing.T) {
	base := fixture.DiscordHandler()

	var posts atomic.Int64

	db, setup, store, binding := deliveryService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		base.ServeHTTP(w, r)
	}))

	id := queueNotification(t, db, store, binding, "unknown")

	for attempt := 1; attempt <= notification.DeliveryAttempts; attempt++ {
		if err := setup.delivery.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}

		message, err := readIntegrationMessage(t.Context(), db, id)
		if err != nil || message.Attempts != attempt || posts.Load() != 2 {
			t.Fatal(message, err, posts.Load())
		}

		if attempt == notification.DeliveryAttempts {
			if message.State != core.MessageUnverified || message.NextAttemptAt != 0 {
				t.Fatal("receipt lookup did not terminate", message)
			}

			break
		}

		if message.State != core.MessageUncertain || message.NextAttemptAt <= time.Now().Unix() {
			t.Fatal("missing automatic receipt check", message)
		}

		if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", id).Update("next_attempt_at", time.Now().Unix()-1).Error; err != nil {
			t.Fatal(err)
		}
	}

	items, err := setup.ServerMessagePage(t.Context(), "first", binding, accessperm.All(), "failed", pagination.Request{Page: 1, Size: pagination.DefaultSize})
	if err != nil || len(items.Items) != 1 || items.Items[0].CanRetry {
		t.Fatal("missing receipt exposed a resend", items, err)
	}

	if err := store.RetryMessage(t.Context(), binding, id, []serverevents.Category{serverevents.GameEvents}, time.Now()); !errors.Is(err, repository.ErrIntegrationConflict) {
		t.Fatal("unsafe retry accepted", err)
	}
}

func TestDeliveryBackoffDoesNotExtendGlobalCooldown(t *testing.T) {
	ctx := t.Context()
	db, setup, store, first := deliveryService(t, fixture.DiscordHandler())
	id := queueNotification(t, db, store, first, "late-retry")

	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", id).Update("attempts", 2).Error; err != nil {
		t.Fatal(err)
	}

	setup.delivery.Providers["discord"] = &fakeMessageProvider{
		check: func(context.Context, repository.IntegrationClaim) error {
			return &core.DeliveryFailure{Message: "Limited", Global: true, RetryAfter: time.Second}
		},
	}

	before := time.Now()

	if err := setup.delivery.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	row, err := readIntegrationMessage(ctx, db, id)
	if err != nil || row.NextAttemptAt < before.Add(2*time.Minute).Unix() {
		t.Fatal("third attempt lost its individual backoff", row, err)
	}

	binding := cardBinding(t, store, first)
	binding.ID, binding.ServerID, binding.DestinationID = "other", "second", "402"
	binding.Card.Enabled = true
	binding.Card.Fields = []string{"players"}

	if err := store.CreateBinding(ctx, binding); err != nil {
		t.Fatal(err)
	}

	other := queueNotification(t, db, store, binding.ID, "waiting")
	if card, err := store.ClaimCard(ctx, before); err != nil || card != nil {
		t.Fatal("card ignored the global cooldown", card, err)
	}

	after := time.Now().Add(2 * time.Second)
	if next, err := store.ClaimMessage(ctx, after); err != nil || next == nil || next.ID != other {
		t.Fatal("one notification's backoff blocked another channel", next, err)
	}
}

func TestDeliveryRateLimitDoesNotBypassAttemptLimit(t *testing.T) {
	for _, global := range []bool{false, true} {
		for _, method := range []string{http.MethodPost, http.MethodGet} {
			t.Run(fmt.Sprintf("%s/global_%t", method, global), func(t *testing.T) {
				ctx := t.Context()
				base := fixture.DiscordHandler()
				db, setup, store, first := deliveryService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/channels/400/messages" {
						if r.Method != method {
							t.Errorf("unexpected Discord request: %s", r.Method)
						}

						w.WriteHeader(http.StatusTooManyRequests)
						_, _ = fmt.Fprintf(w, `{"retry_after":120,"global":%t}`, global)

						return
					}

					base.ServeHTTP(w, r)
				}))

				initial, terminal := notification.DeliveryPending, notification.DeliveryFailed
				if method == http.MethodGet {
					initial, terminal = core.MessageUncertain, core.MessageUnverified
				}

				id := queueNotification(t, db, store, first, "throttled")
				if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", id).
					Updates(map[string]any{"state": initial, "attempts": notification.DeliveryAttempts - 1}).Error; err != nil {
					t.Fatal(err)
				}

				if err := setup.delivery.RunOnce(ctx); err != nil {
					t.Fatal(err)
				}

				row, err := readIntegrationMessage(ctx, db, id)
				if err != nil || row.State != terminal || row.NextAttemptAt != 0 || row.Attempts != notification.DeliveryAttempts {
					t.Fatal("last rate limit did not settle immediately", row, err)
				}

				items, err := store.MessageStatusPage(ctx, first, []serverevents.Category{serverevents.GameEvents}, "failed", pagination.Request{Page: 1, Size: pagination.DefaultSize})
				if err != nil || len(items.Items) != 1 || items.Items[0].CanRetry != (method == http.MethodPost) {
					t.Fatal("unsafe retry eligibility", items, err)
				}

				binding, err := store.GetBinding(ctx, first)
				if err != nil {
					t.Fatal(err)
				}

				binding.Enabled = false
				if err := store.UpdateBinding(ctx, binding); err != nil {
					t.Fatal(err)
				}

				binding.ID, binding.ServerID, binding.Enabled, binding.Card.Enabled = "shared", "second", true, true
				if err := store.CreateBinding(ctx, binding); err != nil {
					t.Fatal(err)
				}

				queueNotification(t, db, store, binding.ID, "waiting")

				now := time.Now()
				if next, err := store.ClaimMessage(ctx, now.Add(time.Minute)); err != nil || next != nil {
					t.Fatal("disabled source lost its notification gate", next, err)
				}

				if card, err := store.ClaimCard(ctx, now.Add(time.Minute)); err != nil || card != nil {
					t.Fatal("disabled source lost its card gate", card, err)
				}

				binding.ID, binding.DestinationID = "other", "402"
				if err := store.CreateBinding(ctx, binding); err != nil {
					t.Fatal(err)
				}

				if card, err := store.ClaimCard(ctx, now.Add(time.Minute)); err != nil || (card == nil) != global || card != nil && card.BindingID != "other" {
					t.Fatal("wrong cooldown scope", card, err)
				}

				if next, err := store.ClaimMessage(ctx, now.Add(3*time.Minute)); err != nil || next == nil || next.BindingID != "shared" {
					t.Fatal("channel did not reopen", next, err)
				}

				if row, err := readIntegrationMessage(ctx, db, id); err != nil || row.State != terminal || row.NextAttemptAt != 0 {
					t.Fatal("disabled delivery needed another claim to settle", row, err)
				}
			})
		}
	}
}

func TestDeliveryExpiryPreservesProviderCooldownAndReceiptSafety(t *testing.T) {
	for _, initial := range []notification.DeliveryState{notification.DeliveryPending, core.MessageUncertain} {
		t.Run(string(initial), func(t *testing.T) {
			ctx := t.Context()
			db, setup, store, binding := deliveryService(t, fixture.DiscordHandler())
			id := queueNotification(t, db, store, binding, "throttled")

			if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", id).Update("state", initial).Error; err != nil {
				t.Fatal(err)
			}

			setup.delivery.Providers["discord"] = &fakeMessageProvider{
				check: func(context.Context, repository.IntegrationClaim) error {
					return &core.DeliveryFailure{Message: "Limited", RetryAfter: 2 * notification.DeliveryTTL}
				},
			}

			if err := setup.delivery.RunOnce(ctx); err != nil {
				t.Fatal(err)
			}

			wantState, wantError := notification.DeliveryFailed, "Limited"
			if initial == core.MessageUncertain {
				wantState, wantError = core.MessageUnverified, core.UnverifiedMessage
			}

			row, err := readIntegrationMessage(ctx, db, id)
			if err != nil || row.State != wantState || row.Error != wantError || row.NextAttemptAt != 0 || row.Attempts != 1 {
				t.Fatal("oversized retry-after did not settle the notification", row, err)
			}

			if err := setup.retrySingleServerMessage(ctx, "first", accessperm.All(), id); !errors.Is(err, repository.ErrIntegrationConflict) {
				t.Fatal("accepted a retry that cannot outlive the cooldown", err)
			}

			now := time.Now().Add(notification.DeliveryTTL)
			if err := store.PruneMessageHistory(ctx, now, 0); err != nil {
				t.Fatal(err)
			}

			if _, err := store.EnqueueMessage(ctx, binding, "fresh", serverevents.GameEvents, row.Payload, now); err != nil {
				t.Fatal(err)
			}

			if next, err := store.ClaimMessage(ctx, now); err != nil || next != nil {
				t.Fatal("expiry discarded the longer provider cooldown", next, err)
			}
		})
	}
}

func TestDeliveryPreservesPermissionErrorNearDeadline(t *testing.T) {
	ctx := t.Context()
	db, setup, store, binding := deliveryService(t, fixture.DiscordHandler())
	id := queueNotification(t, db, store, binding, "blocked")

	created := time.Now().Add(-notification.DeliveryTTL + 20*time.Second)
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", id).Update("created_at", created.Unix()).Error; err != nil {
		t.Fatal(err)
	}

	const reason = "Destination permission denied"

	setup.delivery.Providers["discord"] = &fakeMessageProvider{
		check: func(context.Context, repository.IntegrationClaim) error {
			return &core.DeliveryFailure{Message: reason, Permanent: true, Blocked: true}
		},
	}

	if err := setup.delivery.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	row, err := readIntegrationMessage(ctx, db, id)
	if err != nil || row.State != core.MessageDestinationBlocked || row.Error != reason || row.NextAttemptAt != 0 {
		t.Fatal("backoff obscured a permission failure", row, err)
	}
}

func TestDeliveryExpiredClaimDoesNotContactProvider(t *testing.T) {
	ctx := t.Context()
	db, setup, store, binding := deliveryService(t, fixture.DiscordHandler())
	id := queueNotification(t, db, store, binding, "late-check")

	now := time.Now().Add(-notification.DeliveryTTL)
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", id).
		Updates(map[string]any{"created_at": now.Unix(), "state": core.MessageUncertain, "next_attempt_at": now.Unix()}).Error; err != nil {
		t.Fatal(err)
	}

	claim, err := store.ClaimMessage(ctx, now)
	if err != nil || claim == nil || !claim.Reconcile {
		t.Fatal(claim, err)
	}

	setup.delivery.Providers["discord"] = &fakeMessageProvider{
		check: func(context.Context, repository.IntegrationClaim) error {
			t.Fatal("contacted provider after the notification expired")

			return nil
		},
	}

	if err := setup.delivery.deliver(ctx, *claim); err != nil {
		t.Fatal(err)
	}

	row, err := readIntegrationMessage(ctx, db, id)
	if err != nil || row.State != core.MessageUnverified || row.Error != core.UnverifiedMessage || row.NextAttemptAt != 0 {
		t.Fatal("expired receipt check became resendable", row, err)
	}
}

func TestDeliveryRetriesAreBoundedSanitizedAndExplicitlyRecoverable(t *testing.T) {
	db, setup, store, binding := deliveryService(t, fixture.DiscordHandler())
	provider := &fakeMessageProvider{check: func(context.Context, repository.IntegrationClaim) error {
		return errors.New("private-token-must-not-escape")
	}}
	setup.delivery.Providers["discord"] = provider

	id := queueNotification(t, db, store, binding, "retry")
	if err := setup.delivery.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	message, err := readIntegrationMessage(t.Context(), db, id)
	if err != nil || message.State != notification.DeliveryPending || message.NextAttemptAt <= time.Now().Unix() || strings.Contains(message.Error, "private-token") {
		t.Fatal(message, err)
	}

	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", id).Updates(map[string]any{"attempts": notification.DeliveryAttempts - 1, "next_attempt_at": time.Now().Unix() - 1}).Error; err != nil {
		t.Fatal(err)
	}

	if err := setup.delivery.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	message, err = readIntegrationMessage(t.Context(), db, id)
	if err != nil || message.State != notification.DeliveryFailed || message.NextAttemptAt != 0 {
		t.Fatal(message, err)
	}

	provider.check = nil

	if err := setup.retrySingleServerMessage(t.Context(), "first", accessperm.All(), id); err != nil {
		t.Fatal(err)
	}

	if err := setup.delivery.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}

	message, err = readIntegrationMessage(t.Context(), db, id)
	if err != nil || message.State != notification.DeliveryDelivered || message.Attempts != 1 {
		t.Fatal(message, err)
	}
}

func TestSlowDestinationDoesNotBlockOtherDestinations(t *testing.T) {
	db, setup, store, first := deliveryService(t, fixture.DiscordHandler())

	binding, err := store.GetBinding(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}

	binding.ID, binding.ServerID, binding.DestinationID = "second-binding", "second", "402"
	if err := store.CreateBinding(t.Context(), binding); err != nil {
		t.Fatal(err)
	}

	entered, delivered := make(chan struct{}, 1), make(chan struct{}, 3)
	setup.delivery.Providers["discord"] = &fakeMessageProvider{
		check: func(ctx context.Context, claim repository.IntegrationClaim) error {
			if claim.DestinationID == "400" {
				entered <- struct{}{}

				<-ctx.Done()

				return ctx.Err()
			}

			return nil
		},
		send: func(context.Context, repository.IntegrationClaim) (string, error) {
			delivered <- struct{}{}
			return "receipt", nil
		},
	}

	queueNotification(t, db, store, first, "slow")

	setup.Start(t.Context())
	defer setup.Close()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("slow destination was not started")
	}

	for _, id := range []string{"one", "two", "three"} {
		queueNotification(t, db, store, binding.ID, id)
	}

	for range 3 {
		select {
		case <-delivered:
		case <-time.After(3 * time.Second):
			t.Fatal("slow destination blocked another destination")
		}
	}
}

func TestPermanentDeliveryFailuresPauseOnlyTheirScopeUntilExplicitRetry(t *testing.T) {
	for _, global := range []bool{false, true} {
		t.Run(fmt.Sprintf("global_%t", global), func(t *testing.T) {
			db, setup, store, first := deliveryService(t, fixture.DiscordHandler())

			binding, err := store.GetBinding(t.Context(), first)
			if err != nil {
				t.Fatal(err)
			}

			binding.ID, binding.ServerID, binding.DestinationID = "second-binding", "second", "402"
			if err := store.CreateBinding(t.Context(), binding); err != nil {
				t.Fatal(err)
			}

			var sends atomic.Int64

			provider := &fakeMessageProvider{check: func(_ context.Context, claim repository.IntegrationClaim) error {
				if global || claim.DestinationID == "400" {
					return &core.DeliveryFailure{Message: "Connection needs attention", Permanent: true, Blocked: true, Global: global}
				}

				return nil
			}, send: func(context.Context, repository.IntegrationClaim) (string, error) {
				sends.Add(1)
				return "receipt", nil
			}}
			setup.delivery.Providers["discord"] = provider
			id := queueNotification(t, db, store, first, "blocked")
			queueNotification(t, db, store, first, "waiting")
			queueNotification(t, db, store, binding.ID, "other-channel")

			if err := setup.delivery.RunOnce(t.Context()); err != nil {
				t.Fatal(err)
			}

			if err := setup.delivery.RunOnce(t.Context()); err != nil {
				t.Fatal(err)
			}

			expected := int64(1)
			if global {
				expected = 0
			}

			if sends.Load() != expected {
				t.Fatal("permanent failure did not isolate its scope", sends.Load())
			}

			provider.check = nil

			if err := setup.retrySingleServerMessage(t.Context(), "first", accessperm.All(), id); err != nil {
				t.Fatal(err)
			}

			for range 2 {
				if err := setup.delivery.RunOnce(t.Context()); err != nil {
					t.Fatal(err)
				}
			}

			if sends.Load() != expected+2 {
				t.Fatal("explicit retry did not release pending work", sends.Load())
			}
		})
	}
}
