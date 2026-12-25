package repository_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/serverevents"
	"campfire/internal/shared/limits"
)

func enqueueDelivery(t *testing.T, store *repository.IntegrationRepository, bindingID, eventID string) core.Message {
	t.Helper()

	binding, err := store.GetBinding(t.Context(), bindingID)
	if err != nil {
		t.Fatal(err)
	}

	payload, err := json.Marshal(serverevents.Event{ID: eventID, ServerID: binding.ServerID, Category: serverevents.GameEvents, Type: "player.joined", Title: "Player joined", OccurredAt: time.Now().Unix(), Data: map[string]any{"state": "ready"}})
	if err != nil {
		t.Fatal(err)
	}

	message, err := store.EnqueueMessage(t.Context(), bindingID, eventID, serverevents.GameEvents, payload, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	return message
}

func TestIntegrationClaimsSerializeDestinationsAndFenceStaleCompletion(t *testing.T) {
	db, store, source := integrationStore(t)
	enqueueDelivery(t, store, "binding", "one")
	enqueueDelivery(t, store, "binding", "two")

	now := time.Now()

	var wg sync.WaitGroup

	var mu sync.Mutex

	var claims []*repository.IntegrationClaim

	for range 8 {
		wg.Go(func() {
			claim, err := store.ClaimMessage(t.Context(), now)
			if err != nil {
				t.Error(err)
				return
			}

			if claim != nil {
				mu.Lock()

				claims = append(claims, claim)
				mu.Unlock()
			}
		})
	}

	wg.Wait()

	if len(claims) != 1 {
		t.Fatal("destination was claimed concurrently", len(claims))
	}

	old := *claims[0]
	if err := store.BeginMessageSend(t.Context(), old); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = reopened.Close() })

	store = repository.NewIntegrationRepository(reopened.ORM())

	recovered, err := store.ClaimMessage(t.Context(), now.Add(core.DeliveryLease+time.Second))
	if err != nil || recovered == nil || !recovered.Reconcile || recovered.ID != old.ID {
		t.Fatal("lost send was not recovered as uncertain", recovered, err)
	}

	if err := store.FinishMessage(t.Context(), old, "stale", notification.Outcome{State: notification.DeliveryDelivered, At: now}); !errors.Is(err, repository.ErrIntegrationConflict) {
		t.Fatal("stale worker replaced current lease", err)
	}

	if err := store.FinishMessage(t.Context(), *recovered, "receipt", notification.Outcome{State: notification.DeliveryDelivered, At: now}); err != nil {
		t.Fatal(err)
	}

	next, err := store.ClaimMessage(t.Context(), now.Add(core.DeliveryLease+2*time.Second))
	if err != nil || next == nil || next.ID == old.ID || next.Reconcile {
		t.Fatal("completed head blocked the next event", next, err)
	}
}

func TestIntegrationClaimChecksDisablingChangesAndRateScopes(t *testing.T) {
	_, store, _ := integrationStore(t)
	enqueueDelivery(t, store, "binding", "one")

	now := time.Now()

	claim, err := store.ClaimMessage(t.Context(), now)
	if err != nil || claim == nil {
		t.Fatal(claim, err)
	}

	binding, err := store.GetBinding(t.Context(), "binding")
	if err != nil {
		t.Fatal(err)
	}

	binding.Enabled = false
	if err := store.UpdateBinding(t.Context(), binding); err != nil {
		t.Fatal(err)
	}

	if err := store.BeginMessageSend(t.Context(), *claim); !errors.Is(err, repository.ErrIntegrationDisabled) {
		t.Fatal("disabled binding allowed a post", err)
	}

	if err := store.FinishMessage(t.Context(), *claim, "", notification.Outcome{State: notification.DeliveryPending, Next: now, At: now}); err != nil {
		t.Fatal(err)
	}

	if next, err := store.ClaimMessage(t.Context(), now); err != nil || next != nil {
		t.Fatal("disabled binding was claimed", next, err)
	}

	binding.Enabled = true
	if err := store.UpdateBinding(t.Context(), binding); err != nil {
		t.Fatal(err)
	}

	if err := store.CreateBinding(t.Context(), core.Binding{ID: "other-channel", IntegrationID: "chat", ServerID: "second", DestinationID: "other", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	enqueueDelivery(t, store, "other-channel", "other")

	claim, err = store.ClaimMessage(t.Context(), now)
	if err != nil || claim == nil || claim.BindingID != "binding" {
		t.Fatal(claim, err)
	}

	deadline := now.Add(10 * time.Minute)
	if err := store.FinishMessage(t.Context(), *claim, "", notification.Outcome{State: core.MessageGlobalLimited, Error: "Rate limited", Next: deadline, CooldownUntil: deadline, At: now}); err != nil {
		t.Fatal(err)
	}

	if next, err := store.ClaimMessage(t.Context(), now.Add(time.Minute)); err != nil || next != nil {
		t.Fatal("global cooldown did not block another channel", next, err)
	}

	claim, err = store.ClaimMessage(t.Context(), deadline.Add(time.Second))
	if err != nil || claim == nil {
		t.Fatal(claim, err)
	}

	local := deadline.Add(time.Minute)
	if err := store.FinishMessage(t.Context(), *claim, "", notification.Outcome{State: core.MessageRateLimited, Error: "Channel rate limited", Next: local, CooldownUntil: local, At: now}); err != nil {
		t.Fatal(err)
	}

	next, err := store.ClaimMessage(t.Context(), deadline.Add(2*time.Second))
	if err != nil || next == nil || next.BindingID == claim.BindingID {
		t.Fatal("one channel's cooldown blocked another channel", next, err)
	}
}

func TestIntegrationCooldownSurvivesRetryRetentionAndRestart(t *testing.T) {
	db, store, source := integrationStore(t)
	ctx := t.Context()

	binding, err := store.GetBinding(ctx, "binding")
	if err != nil {
		t.Fatal(err)
	}

	binding.ID, binding.ServerID, binding.DestinationID = "other", "second", "another"
	if err := store.CreateBinding(ctx, binding); err != nil {
		t.Fatal(err)
	}

	first := enqueueDelivery(t, store, "binding", "old")
	second := enqueueDelivery(t, store, "other", "retry")
	now := time.Now()

	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id IN ?", []int64{first.ID, second.ID}).
		Update("attempts", notification.DeliveryAttempts-1).Error; err != nil {
		t.Fatal(err)
	}

	long, err := store.ClaimMessage(ctx, now)
	if err != nil || long == nil || long.ID != first.ID {
		t.Fatal(long, err)
	}

	short, err := store.ClaimMessage(ctx, now)
	if err != nil || short == nil || short.ID != second.ID {
		t.Fatal(short, err)
	}

	until := now.Add(5 * time.Minute)
	if err := store.FinishMessage(ctx, *long, "", notification.Outcome{State: core.MessageGlobalLimited, Error: "Rate limited", CooldownUntil: until, At: now}); err != nil {
		t.Fatal(err)
	}

	if err := store.FinishMessage(ctx, *short, "", notification.Outcome{State: core.MessageGlobalLimited, Error: "Rate limited", CooldownUntil: now.Add(time.Minute), At: now}); err != nil {
		t.Fatal(err)
	}

	if err := store.RetryMessage(ctx, second.BindingID, second.ID, []serverevents.Category{serverevents.GameEvents}, now); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", first.ID).
		Update("created_at", now.Add(-100*limits.Day).Unix()).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.PruneMessageHistory(ctx, now, limits.Day); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = reopened.Close() })

	store = repository.NewIntegrationRepository(reopened.ORM())

	if next, err := store.ClaimMessage(ctx, until.Add(-time.Second)); err != nil || next != nil {
		t.Fatal("retry escaped the longer cooldown", next, err)
	}

	if card, err := store.ClaimCard(ctx, until.Add(-time.Second)); err != nil || card != nil {
		t.Fatal("card escaped the longer cooldown", card, err)
	}

	if next, err := store.ClaimMessage(ctx, until); err != nil || next == nil || next.ID != second.ID || next.Attempts != 1 {
		t.Fatal("retry did not resume at expiry", next, err)
	}
}

func TestIntegrationCooldownUpgradePreservesScopes(t *testing.T) {
	db, store, source := integrationStore(t)
	ctx := t.Context()
	now := time.Now()

	if err := db.ORM().Migrator().DropTable(&database.IntegrationCooldown{}); err != nil {
		t.Fatal(err)
	}

	rows := []database.IntegrationMessage{
		{EventID: "send", State: core.MessageRateLimited, NextAttemptAt: now.Add(3 * time.Minute).Unix()},
		{EventID: "check", State: core.MessageUncertain, NextAttemptAt: now.Add(4 * time.Minute).Unix()},
		{EventID: "global", State: core.MessageGlobalUncertain, NextAttemptAt: now.Add(2 * time.Minute).Unix()},
		{EventID: "live", State: core.MessageGlobalLimited, NextAttemptAt: now.Add(time.Minute).Unix()},
	}

	for i := range rows {
		rows[i].BindingID, rows[i].DestinationID, rows[i].Category = "binding", "channel", serverevents.GameEvents
		rows[i].CreatedAt, rows[i].Attempts, rows[i].Payload = now.Unix(), notification.DeliveryAttempts, json.RawMessage(`{}`)
	}

	rows[1].Attempts = 8 // A final receipt check under the legacy policy.
	rows[3].Attempts = 1

	if err := db.ORM().Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.CreateBinding(ctx, core.Binding{ID: "other", IntegrationID: "chat", ServerID: "second", DestinationID: "another", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	enqueueDelivery(t, store, "other", "waiting")

	upgraded := upgradeDeliveryStore(t, db, source)
	store = repository.NewIntegrationRepository(upgraded.ORM())

	if row, err := readIntegrationMessage(ctx, upgraded, rows[3].ID); err != nil || row.State != core.MessageGlobalLimited || row.NextAttemptAt != rows[3].NextAttemptAt {
		t.Fatal("upgrade retired a live retry", row, err)
	}

	for i, state := range []notification.DeliveryState{notification.DeliveryFailed, core.MessageUnverified, core.MessageUnverified} {
		if row, err := readIntegrationMessage(ctx, upgraded, rows[i].ID); err != nil || row.State != state || row.NextAttemptAt != 0 {
			t.Fatal("old exhausted delivery was not retired", row, err)
		}
	}

	if next, err := store.ClaimMessage(ctx, now.Add(time.Minute)); err != nil || next != nil {
		t.Fatal("upgrade lost the global gate", next, err)
	}

	if next, err := store.ClaimMessage(ctx, now.Add(2*time.Minute)); err != nil || next == nil || next.BindingID != "other" {
		t.Fatal("local gate blocked another channel", next, err)
	}

	if card, err := store.ClaimCard(ctx, now.Add(3*time.Minute)); err != nil || card != nil {
		t.Fatal("upgrade lost the longer channel gate", card, err)
	}

	if card, err := store.ClaimCard(ctx, now.Add(4*time.Minute)); err != nil || card == nil || card.BindingID != "binding" {
		t.Fatal("upgraded channel did not reopen", card, err)
	}
}

func TestIntegrationCooldownKeepsChannelReceiptChecksReadOnly(t *testing.T) {
	_, store, _ := integrationStore(t)
	ctx := t.Context()
	message := enqueueDelivery(t, store, "binding", "receipt")
	now := time.Now()

	claim, err := store.ClaimMessage(ctx, now)
	if err != nil || claim == nil {
		t.Fatal(claim, err)
	}

	// An ambiguous POST followed by a limited nonce retry still needs a lookup.
	until := now.Add(time.Minute)
	if err := store.FinishMessage(ctx, *claim, "", notification.Outcome{State: core.MessageLocalUncertain, Error: "Rate limited", Next: until, CooldownUntil: until, At: now}); err != nil {
		t.Fatal(err)
	}

	enqueueDelivery(t, store, "binding", "waiting")

	if next, err := store.ClaimMessage(ctx, until.Add(-time.Second)); err != nil || next != nil {
		t.Fatal("channel reopened before the receipt-check cooldown", next, err)
	}

	if next, err := store.ClaimMessage(ctx, until); err != nil || next == nil || next.ID != message.ID || !next.Reconcile {
		t.Fatal("rate-limited ambiguous delivery allowed a new POST", next, err)
	}
}

func TestIntegrationExpiryPreservesInFlightSettlement(t *testing.T) {
	for _, phase := range []notification.DeliveryState{core.MessageSending, core.MessageReconciling} {
		t.Run(string(phase), func(t *testing.T) {
			db, store, _ := integrationStore(t)
			ctx := t.Context()
			message := enqueueDelivery(t, store, "binding", "original")
			deadline := notification.DeliveryDeadline(message.CreatedAt)
			before := deadline.Add(-time.Second)

			if phase == core.MessageReconciling {
				if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", message.ID).Update("state", core.MessageUncertain).Error; err != nil {
					t.Fatal(err)
				}
			}

			claim, err := store.ClaimMessage(ctx, before)
			if err != nil || claim == nil || claim.Reconcile != (phase == core.MessageReconciling) {
				t.Fatal(claim, err)
			}

			if !claim.Reconcile {
				if err := store.BeginMessageSend(ctx, *claim); err != nil {
					t.Fatal(err)
				}
			}

			fresh, err := store.EnqueueMessage(ctx, "binding", "fresh", serverevents.GameEvents, message.Payload, deadline)
			if err != nil {
				t.Fatal(err)
			}

			if next, err := store.ClaimMessage(ctx, deadline); err != nil || next != nil {
				t.Fatal("destination reopened during settlement", next, err)
			}

			receipt := "accepted"
			out := notification.Outcome{At: before, State: notification.DeliveryDelivered}

			if claim.Reconcile {
				receipt = ""
				out.State, out.CooldownUntil = core.MessageGlobalUncertain, deadline.Add(time.Minute)
			}

			if err := store.FinishMessage(ctx, *claim, receipt, out); err != nil {
				t.Fatal("expiry stole the settlement lease", err)
			}

			row, err := readIntegrationMessage(ctx, db, message.ID)
			if err != nil || row.ExternalMessageID != receipt {
				t.Fatal("lost receipt", row, err)
			}

			if claim.Reconcile {
				if row.State != core.MessageUnverified {
					t.Fatal("unconfirmed message became resendable", row)
				}

				if next, err := store.ClaimMessage(ctx, deadline.Add(notification.SettlementTimeout)); err != nil || next != nil {
					t.Fatal("lost rate limit during settlement", next, err)
				}
			} else if row.State != notification.DeliveryDelivered || row.DeliveredAt != before.Unix() {
				t.Fatal("successful delivery marked expired", row)
			}

			if next, err := store.ClaimMessage(ctx, deadline.Add(time.Minute)); err != nil || next == nil || next.ID != fresh.ID {
				t.Fatal("fresh work did not resume", next, err)
			}
		})
	}
}

func TestIntegrationRetryRequiresTimeAfterCooldown(t *testing.T) {
	for _, tc := range []struct {
		scope  string
		offset time.Duration
		want   bool
	}{
		{"", 0, false},
		{"channel", time.Second, false},
		{"channel", -time.Second, true},
		{"another", time.Second, true},
	} {
		t.Run(tc.scope+"/"+tc.offset.String(), func(t *testing.T) {
			db, store, _ := integrationStore(t)
			ctx := t.Context()
			message := enqueueDelivery(t, store, "binding", "failed")
			categories := []serverevents.Category{serverevents.GameEvents}

			if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", message.ID).
				Updates(map[string]any{"state": notification.DeliveryFailed, "attempts": notification.DeliveryAttempts, "next_attempt_at": 0}).Error; err != nil {
				t.Fatal(err)
			}

			until := notification.DeliveryDeadline(message.CreatedAt).Add(tc.offset)
			if err := db.ORM().Create(&database.IntegrationCooldown{IntegrationID: "chat", DestinationID: tc.scope, ExpiresAt: until.Unix()}).Error; err != nil {
				t.Fatal(err)
			}

			statuses, err := store.MessageStatusPage(ctx, "binding", categories, "failed", pagination.Request{Page: 1, Size: pagination.DefaultSize})
			if err != nil || len(statuses.Items) != 1 || statuses.Items[0].CanRetry != tc.want {
				t.Fatal("wrong history eligibility", statuses, err)
			}

			access := repository.ServerActivityAccess{Categories: categories, ManageIntegrations: true}

			details, err := repository.NewServerActivityRepository(db.ORM()).Details(ctx, "first", "integration_message:"+strconv.FormatInt(message.ID, 10), access)
			if err != nil || details.Notification == nil || details.Notification.CanRetry != tc.want {
				t.Fatal("wrong activity eligibility", details.Notification, err)
			}

			err = store.RetryMessage(ctx, "binding", message.ID, categories, time.Now())
			if tc.want && err != nil || !tc.want && !errors.Is(err, repository.ErrIntegrationConflict) {
				t.Fatal("wrong retry decision", err)
			}
		})
	}
}

func TestIntegrationMessageExpiryFencesClaimsAndManualRetries(t *testing.T) {
	db, store, _ := integrationStore(t)
	ctx := t.Context()
	categories := []serverevents.Category{serverevents.GameEvents}
	message := enqueueDelivery(t, store, "binding", "retry")

	deadline := notification.DeliveryDeadline(message.CreatedAt)
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", message.ID).
		Updates(map[string]any{"state": notification.DeliveryFailed, "next_attempt_at": 0}).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.RetryMessage(ctx, message.BindingID, message.ID, categories, deadline); !errors.Is(err, repository.ErrIntegrationConflict) {
		t.Fatal("retry at deadline succeeded", err)
	}

	before := deadline.Add(-time.Second)
	if err := store.RetryMessage(ctx, message.BindingID, message.ID, categories, before); err != nil {
		t.Fatal(err)
	}

	claim, err := store.ClaimMessage(ctx, before)
	if err != nil || claim == nil || claim.CreatedAt != message.CreatedAt {
		t.Fatal("manual retry extended the notification lifetime", claim, err)
	}

	for _, at := range []time.Time{deadline, deadline.Add(notification.SettlementTimeout)} {
		if next, err := store.ClaimMessage(ctx, at); err != nil || next != nil {
			t.Fatal("expired pre-send lease was reclaimed", next, err)
		}
	}

	row, err := readIntegrationMessage(ctx, db, message.ID)
	if err != nil || row.State != notification.DeliveryFailed || row.Error != notification.ExpiredMessage || row.NextAttemptAt != 0 {
		t.Fatal("expired pre-send claim did not settle", row, err)
	}

	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", message.ID).
		Update("created_at", time.Now().Add(-notification.DeliveryTTL).Unix()).Error; err != nil {
		t.Fatal(err)
	}

	history, err := store.MessageStatusPage(ctx, message.BindingID, categories, "failed", pagination.Request{Page: 1, Size: pagination.DefaultSize})
	if err != nil || len(history.Items) != 1 || history.Items[0].CanRetry {
		t.Fatal("history offered an expired retry", history, err)
	}
}

func TestIntegrationMessageExpiryIgnoresPausesAndProtectsLiveLeases(t *testing.T) {
	db, store, _ := integrationStore(t)
	ctx := t.Context()
	now := time.Now().Truncate(time.Second)
	cutoff := now.Add(-notification.DeliveryTTL).Unix()
	future := now.Add(time.Minute).Unix()

	rows := []database.IntegrationMessage{
		{EventID: "paused", State: core.MessageCredentialsBlocked, CreatedAt: cutoff},
		{EventID: "paused-channel", State: core.MessageDestinationBlocked, CreatedAt: cutoff},
		{EventID: "long-limit", State: core.MessageGlobalLimited, CreatedAt: cutoff, NextAttemptAt: future},
		{EventID: "lost-send", State: core.MessageSending, CreatedAt: cutoff, NextAttemptAt: now.Unix()},
		{EventID: "checking", State: core.MessageGlobalUncertain, CreatedAt: cutoff, NextAttemptAt: future},
		{EventID: "legacy-check", State: core.MessageReconciling, CreatedAt: now.Unix(), Attempts: notification.DeliveryAttempts, NextAttemptAt: now.Unix()},
		{EventID: "legacy-send", State: notification.DeliveryPending, CreatedAt: now.Unix(), Attempts: notification.DeliveryAttempts + 1, NextAttemptAt: future},
		{EventID: "final-send", State: core.MessageSending, CreatedAt: now.Unix(), Attempts: notification.DeliveryAttempts, NextAttemptAt: future},
	}
	for i := range rows {
		rows[i].BindingID, rows[i].DestinationID = "binding", "channel"
		rows[i].Category, rows[i].Payload = serverevents.GameEvents, json.RawMessage(`{}`)
	}

	if err := db.ORM().Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	binding, err := store.GetBinding(ctx, "binding")
	if err != nil {
		t.Fatal(err)
	}

	binding.Enabled = false
	if err := store.UpdateBinding(ctx, binding); err != nil {
		t.Fatal(err)
	}

	if claim, err := store.ClaimMessage(ctx, now); err != nil || claim != nil {
		t.Fatal(claim, err)
	}

	for _, row := range rows {
		got, err := readIntegrationMessage(ctx, db, row.ID)
		if err != nil {
			t.Fatal(err)
		}

		wantState, wantError := notification.DeliveryFailed, notification.ExpiredMessage

		switch row.EventID {
		case "final-send":
			if got.State != core.MessageSending || got.NextAttemptAt != future {
				t.Fatal("sweeping stole an active final attempt", got)
			}

			continue
		case "lost-send", "checking", "legacy-check":
			wantState, wantError = core.MessageUnverified, core.UnverifiedMessage
		case "legacy-send":
			wantError = core.ExhaustedMessage
		}

		if got.State != wantState || got.Error != wantError || got.NextAttemptAt != 0 {
			t.Fatal("incorrect terminal outcome behind a disabled binding", got)
		}
	}

	binding.Enabled = true
	if err := store.UpdateBinding(ctx, binding); err != nil {
		t.Fatal(err)
	}

	fresh := enqueueDelivery(t, store, "binding", "fresh")
	if claim, err := store.ClaimMessage(ctx, time.Unix(future, 0)); err != nil || claim == nil || claim.ID != fresh.ID {
		t.Fatal("old work blocked or displaced fresh delivery", claim, err)
	}
}

func TestIntegrationStatusAndRetryEnforceCategoryAndDestination(t *testing.T) {
	db, store, _ := integrationStore(t)

	message := enqueueDelivery(t, store, "binding", "one")
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", message.ID).Updates(map[string]any{"state": notification.DeliveryFailed, "error": "Retry me", "next_attempt_at": 0}).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := store.EnqueueMessage(t.Context(), "binding", "private", serverevents.ConsoleAlerts, json.RawMessage(`{"title":"private guidance"}`), time.Now()); err != nil {
		t.Fatal(err)
	}

	hidden, err := store.MessageStatusPage(t.Context(), "binding", nil, "", pagination.Request{Page: 1, Size: 1})
	if err != nil || len(hidden.Items) != 0 || hidden.Pagination.TotalItems != 0 {
		t.Fatal("empty source permissions exposed delivery history", hidden, err)
	}

	page, err := store.MessageStatusPage(t.Context(), "binding", []serverevents.Category{serverevents.GameEvents}, "failed", pagination.Request{Page: 1, Size: 1})
	if err != nil || len(page.Items) != 1 || page.Pagination.TotalItems != 1 || page.Pagination.TotalPages != 1 || !page.Items[0].CanRetry {
		t.Fatal("numbered delivery history failed", page, err)
	}

	if err := store.RetryMessage(t.Context(), "binding", message.ID, []serverevents.Category{serverevents.BackupEvents}, time.Now()); !errors.Is(err, repository.ErrIntegrationNotFound) {
		t.Fatal("source permission bypass", err)
	}

	binding, err := store.GetBinding(t.Context(), "binding")
	if err != nil {
		t.Fatal(err)
	}

	binding.DestinationID = "changed"
	if err := store.UpdateBinding(t.Context(), binding); err != nil {
		t.Fatal(err)
	}

	if err := store.RetryMessage(t.Context(), "binding", message.ID, []serverevents.Category{serverevents.GameEvents}, time.Now()); !errors.Is(err, repository.ErrIntegrationConflict) {
		t.Fatal("old channel was retried", err)
	}

	page, err = store.MessageStatusPage(t.Context(), "binding", []serverevents.Category{serverevents.GameEvents}, "failed", pagination.Request{Page: 1, Size: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].CanRetry {
		t.Fatal("unavailable retry remained visible", page, err)
	}
}

func TestStaleCredentialFailuresCannotPauseRotatedConnections(t *testing.T) {
	db, store, _ := integrationStore(t)
	message := enqueueDelivery(t, store, "binding", "rotate")
	now := time.Now()

	claim, err := store.ClaimMessage(t.Context(), now)
	if err != nil || claim == nil {
		t.Fatal(claim, err)
	}

	connection, err := store.GetConnection(t.Context(), "chat")
	if err != nil {
		t.Fatal(err)
	}

	connection.CredentialRef = "rotated"
	if err := store.UpdateConnection(t.Context(), connection); err != nil {
		t.Fatal(err)
	}

	if err := store.FinishMessage(t.Context(), *claim, "", notification.Outcome{State: core.MessageCredentialsBlocked, Error: "Old credential rejected", At: now, Next: now.Add(30 * time.Second)}); err != nil {
		t.Fatal(err)
	}

	saved, err := readIntegrationMessage(t.Context(), db, message.ID)
	if err != nil || saved.State != notification.DeliveryPending || saved.NextAttemptAt <= now.Unix() {
		t.Fatal("stale credentials paused a healthy connection", saved, err)
	}

	// A second rotation during the last attempt must settle the message even
	// if disabling the connection prevents any subsequent worker claim.
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", message.ID).Update("attempts", notification.DeliveryAttempts-1).Error; err != nil {
		t.Fatal(err)
	}

	last := time.Unix(saved.NextAttemptAt, 0)

	claim, err = store.ClaimMessage(t.Context(), last)
	if err != nil || claim == nil || claim.Attempts != notification.DeliveryAttempts {
		t.Fatal(claim, err)
	}

	connection.CredentialRef, connection.Enabled = "rotated-again", false
	if err := store.UpdateConnection(t.Context(), connection); err != nil {
		t.Fatal(err)
	}

	if err := store.FinishMessage(t.Context(), *claim, "", notification.Outcome{State: core.MessageCredentialsBlocked, Error: "Old credential rejected", At: last}); err != nil {
		t.Fatal(err)
	}

	saved, err = readIntegrationMessage(t.Context(), db, message.ID)
	if err != nil || saved.State != notification.DeliveryFailed || saved.NextAttemptAt != 0 || saved.Error != core.ExhaustedMessage {
		t.Fatal("final credential failure remained pending or blocked the replacement", saved, err)
	}
}
