package repository_test

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	core "campfire/internal/campfire/integrations"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/serverevents"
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
		Update("attempts", core.DeliveryAttempts-1).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", first.ID).
		Update("created_at", now.Add(-100*24*time.Hour).Unix()).Error; err != nil {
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

	if err := store.PruneMessageHistory(ctx, now); err != nil {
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
		rows[i].Attempts, rows[i].Payload = core.DeliveryAttempts, json.RawMessage(`{}`)
	}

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

func TestIntegrationStatusAndRetryEnforceCategoryAndDestination(t *testing.T) {
	db, store, _ := integrationStore(t)

	message := enqueueDelivery(t, store, "binding", "one")
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", message.ID).Updates(map[string]any{"state": notification.DeliveryFailed, "error": "Retry me", "next_attempt_at": 0}).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := store.EnqueueMessage(t.Context(), "binding", "private", serverevents.ConsoleAlerts, json.RawMessage(`{"title":"private guidance"}`), time.Now()); err != nil {
		t.Fatal(err)
	}

	items, err := store.MessageStatuses(t.Context(), "binding", []serverevents.Category{serverevents.GameEvents}, 0, "failed")
	if err != nil || len(items) != 1 || !items[0].CanRetry {
		t.Fatal(items, err)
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

	items, err = store.MessageStatuses(t.Context(), "binding", []serverevents.Category{serverevents.GameEvents}, 0, "failed")
	if err != nil || items[0].CanRetry {
		t.Fatal("unavailable retry remained visible", items, err)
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

	if err := store.FinishMessage(t.Context(), *claim, "", notification.Outcome{State: core.MessageCredentialsBlocked, Error: "Old credential rejected", At: now}); err != nil {
		t.Fatal(err)
	}

	saved, err := readIntegrationMessage(t.Context(), db, message.ID)
	if err != nil || saved.State != notification.DeliveryPending || saved.NextAttemptAt <= now.Unix() {
		t.Fatal("stale credentials paused a healthy connection", saved, err)
	}

	// A second rotation during the last attempt must settle the message even
	// if disabling the connection prevents any subsequent worker claim.
	if err := db.ORM().Model(&database.IntegrationMessage{}).Where("id = ?", message.ID).Update("attempts", core.DeliveryAttempts-1).Error; err != nil {
		t.Fatal(err)
	}

	last := time.Unix(saved.NextAttemptAt, 0)

	claim, err = store.ClaimMessage(t.Context(), last)
	if err != nil || claim == nil || claim.Attempts != core.DeliveryAttempts {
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
