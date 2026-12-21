package repository_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
)

func installWebhook(t *testing.T, store *repository.PluginRepository, id, generation string) plugins.Installation {
	t.Helper()

	item := plugins.Installation{
		Manifest: plugins.Manifest{ID: id, Actions: []plugins.Action{
			{ID: "alert", Triggers: []plugins.ActionMode{plugins.ActionWebhook}},
			{ID: "other", Triggers: []plugins.ActionMode{plugins.ActionWebhook}},
		}},
		Digest: "package", ModuleDigest: "module", Generation: generation, State: plugins.Installed,
		ServerIDs: []string{"first", "second"}, Secrets: map[string]string{plugins.WebhookSecretKey: "ref:" + generation},
	}
	if err := store.Create(t.Context(), item); err != nil {
		t.Fatal(err)
	}

	return savePlugin(t, store, item, plugins.Enabled)
}

func webhookRequest(item plugins.Installation, delivery string) plugins.WebhookRequest {
	return plugins.WebhookRequest{
		PluginID: item.Manifest.ID, ActionID: "alert", ServerID: "first", Timestamp: time.Now().Unix(),
		Webhook: plugins.Webhook{DeliveryID: delivery, Body: []byte(" {\"state\":  true} \n")},
	}
}

func TestPluginWebhookGenerationRevocationAndExpiry(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := installWebhook(t, store, "test.hook", "initial")
	req := webhookRequest(item, "first")

	generation, _, err := store.WebhookKey(ctx, req.PluginID, req.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	item.ServerIDs = []string{"first"}
	item = savePlugin(t, store, item, plugins.Enabled)

	if err := store.EnqueueWebhook(ctx, &req, generation); !errors.Is(err, plugins.ErrUnavailable) {
		t.Fatal("unrelated server edit should be retryable", err)
	}

	generation = item.Generation
	item.Secrets[plugins.WebhookSecretKey] = "ref:replacement"
	item = savePlugin(t, store, item, plugins.Enabled)

	if err := store.EnqueueWebhook(ctx, &req, generation); !errors.Is(err, plugins.ErrUnavailable) {
		t.Fatal("accepted a request verified under the retired key", err)
	}

	req.Timestamp -= 301
	if err := store.EnqueueWebhook(ctx, &req, item.Generation); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("accepted an expired signature at enqueue", err)
	}

	req.Timestamp = time.Now().Unix()
	if err := store.EnqueueWebhook(ctx, &req, item.Generation); err != nil {
		t.Fatal(err)
	}

	work := claimPlugin(t, store)
	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
		t.Fatal(err)
	}

	run := pluginActivity(t, store, req.PluginID)[0]
	if !run.CanRetry || store.Retry(ctx, req.PluginID, work.ID, run.Revision) != nil {
		t.Fatal("retry rejected under the original grant")
	}

	retry := claimPlugin(t, store)

	input := make([]byte, len(req.Body))
	if n, ok := retry.Trigger.ReadInput("webhook.body", input); !ok || n != len(input) || string(input) != string(req.Body) || retry.EventID != work.EventID {
		t.Fatal("retry lost immutable input or changed invocation ID")
	}

	item.ServerIDs = []string{"second"}
	item = savePlugin(t, store, item, plugins.Enabled)

	if err := store.EnqueueWebhook(ctx, &req, item.Generation); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("acknowledged duplicate after server revocation", err)
	}

	if _, err := store.Invocation(ctx, retry); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("revoked webhook still executable", err)
	}

	var revoked database.PluginRun
	if err := db.ORM().Take(&revoked, work.ID).Error; err != nil || revoked.State != plugins.RunCancelled || revoked.Payload != nil {
		t.Fatal("revoked webhook retained private input", err)
	}
}

func TestPluginWebhookFailedInputFollowsGrantLifetime(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := installWebhook(t, store, "test.hook", "initial")
	other := installWebhook(t, store, "test.other", "another")

	fail := func(item plugins.Installation, server string) plugins.Work {
		t.Helper()

		req := webhookRequest(item, server)
		req.ServerID = server

		if err := store.EnqueueWebhook(ctx, &req, item.Generation); err != nil {
			t.Fatal(err)
		}

		work := claimPlugin(t, store)
		if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
			t.Fatal(err)
		}

		return work
	}

	first, second := fail(item, "first"), fail(item, "second")
	retained, deleted := fail(other, "first"), fail(other, "second")

	// Make a rewrite of history observable even when revocation happens in the same second.
	now := time.Now().Unix()
	if err := db.ORM().Model(&database.PluginRun{}).Where("state = ?", plugins.RunFailed).
		Updates(map[string]any{"created_at": now - 120, "updated_at": now - 60}).Error; err != nil {
		t.Fatal(err)
	}

	check := func(work plugins.Work, keepInput bool) {
		t.Helper()

		var row database.PluginRun
		if err := db.ORM().Take(&row, work.ID).Error; err != nil {
			t.Fatal(err)
		}

		if row.State != plugins.RunFailed || row.Error != "plugin.execution_failed" || row.CreatedAt != now-120 || row.UpdatedAt != now-60 {
			t.Fatal("revocation rewrote failure history", work.ID, row.State, row.Error, row.CreatedAt, row.UpdatedAt)
		}

		if (row.Payload != nil) != keepInput {
			t.Fatal("unexpected retained webhook input", work.PluginID, work.ServerID, keepInput)
		}
	}

	item.ServerIDs = []string{"second"}
	item = savePlugin(t, store, item, plugins.Enabled)

	check(first, false)
	check(second, true)
	check(retained, true)

	item = savePlugin(t, store, item, plugins.Disabled)

	check(second, true)

	item.ServerIDs = nil
	savePlugin(t, store, item, plugins.Disabled)
	check(second, false)
	check(deleted, true)

	savePlugin(t, store, other, plugins.Disabled)

	if err := repository.NewServerRepository(db.ORM()).BeginDeletion(ctx, "second"); err != nil {
		t.Fatal(err)
	}

	check(deleted, false)
	check(retained, true)

	current, err := store.Get(ctx, other.Manifest.ID)
	if err != nil {
		t.Fatal(err)
	}

	savePlugin(t, store, current, plugins.Enabled)

	if err := store.Retry(ctx, retained.PluginID, retained.ID, retained.Revision); err != nil {
		t.Fatal("uninterrupted grant lost its retry after re-enabling", err)
	}

	retry := claimPlugin(t, store)
	want := webhookRequest(other, "first").Body

	input := make([]byte, len(want))
	if n, ok := retry.Trigger.ReadInput("webhook.body", input); !ok || n != len(input) || string(input) != string(want) {
		t.Fatal("retry lost the retained webhook body")
	}
}

func TestPluginWebhookReplaySurvivesReinstallAndHistoryLoss(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := installWebhook(t, store, "test.hook", "initial")
	req := webhookRequest(item, "retry")

	// Independent panel processes racing on the same delivery share a receipt.
	results := make(chan error, 4)
	for range cap(results) {
		go func() { results <- store.EnqueueWebhook(ctx, &req, item.Generation) }()
	}

	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}

	if got := pluginActivity(t, store, req.PluginID); len(got) != 1 {
		t.Fatal("duplicate ran more than once", len(got))
	}

	item = savePlugin(t, store, item, plugins.Disabled)
	if err := store.Remove(ctx, req.PluginID, item.Generation); err != nil {
		t.Fatal(err)
	}

	item = installWebhook(t, store, req.PluginID, "replacement")
	req.Timestamp++

	req.ActionID, req.ServerID = "other", "second"
	if err := store.EnqueueWebhook(ctx, &req, item.Generation); err != nil {
		t.Fatal(err)
	}

	if got := pluginActivity(t, store, req.PluginID); len(got) != 0 {
		t.Fatal("reinstallation or re-signing reopened the replay window")
	}

	old := time.Now().Unix() - 601
	if err := db.ORM().Model(&database.PluginWebhookReceipt{}).Where("plugin_id = ?", req.PluginID).Update("accepted_at", old).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Create(&database.PluginWebhookReceipt{PluginID: "removed.hook", DeliveryID: "old", AcceptedAt: old}).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.EnqueueWebhook(ctx, &req, item.Generation); err != nil {
		t.Fatal(err)
	}

	if got := pluginActivity(t, store, req.PluginID); len(got) != 1 || got[0].Type != "webhook.other" || got[0].ServerID != "second" {
		t.Fatal("expired receipt blocked a new delivery")
	}

	var remaining int64
	if err := db.ORM().Model(&database.PluginWebhookReceipt{}).Where("accepted_at <= ?", old).Count(&remaining).Error; err != nil || remaining != 0 {
		t.Fatal("expired receipts were not reclaimed", remaining, err)
	}
}

func TestPluginWebhookRateAndQueueRejectionsDoNotSpendReceipts(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := installWebhook(t, store, "test.hook", "initial")
	req := webhookRequest(item, "limited")

	for i := range 30 {
		one := webhookRequest(item, fmt.Sprint(i))
		if err := store.EnqueueWebhook(ctx, &one, item.Generation); err != nil {
			t.Fatal("rate limit before 30 deliveries", i, err)
		}
	}

	req.ActionID, req.ServerID = "other", "second"
	if err := store.EnqueueWebhook(ctx, &req, item.Generation); !errors.Is(err, plugins.ErrQueueFull) {
		t.Fatal("separate rate limit per action or server", err)
	}

	other := installWebhook(t, store, "test.other", "another")

	independent := webhookRequest(other, "0")
	if err := store.EnqueueWebhook(ctx, &independent, other.Generation); err != nil {
		t.Fatal("one plugin consumed another's budget", err)
	}

	if err := db.ORM().Model(&database.PluginWebhookReceipt{}).Where("plugin_id = ?", req.PluginID).Update("accepted_at", time.Now().Unix()-61).Error; err != nil {
		t.Fatal(err)
	}

	rows := make([]database.PluginRun, 256-30)
	for i := range rows {
		rows[i] = database.PluginRun{PluginID: req.PluginID, ServerID: "first", EventID: fmt.Sprint(i), State: plugins.RunPending}
	}

	if err := db.ORM().CreateInBatches(rows, 32).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.EnqueueWebhook(ctx, &req, item.Generation); !errors.Is(err, plugins.ErrQueueFull) {
		t.Fatal("full queue did not reject new delivery", err)
	}

	duplicate := webhookRequest(item, "0")
	if err := store.EnqueueWebhook(ctx, &duplicate, item.Generation); err != nil {
		t.Fatal("full queue rejected duplicate", err)
	}

	if err := db.ORM().Delete(&rows[0]).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.EnqueueWebhook(ctx, &req, item.Generation); err != nil {
		t.Fatal(err)
	}

	if got := pluginActivity(t, store, req.PluginID); got[0].Type != "webhook.other" {
		t.Fatal("previously rate- or queue-limited delivery was silently discarded")
	}
}
