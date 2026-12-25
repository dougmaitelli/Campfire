package repository_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
)

func expirePluginRun(t *testing.T, db *database.Database, id int64) {
	t.Helper()

	if err := db.ORM().Model(&database.PluginRun{}).Where("id = ?", id).Update("next_attempt_at", time.Now().Unix()-1).Error; err != nil {
		t.Fatal(err)
	}
}

func TestPluginExclusiveLeaseAndRecoveryAcrossConnections(t *testing.T) {
	db, _, source := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first", "second"), "enabled")
	publishPluginEvent(t, db, gameFact("first", "one"))
	publishPluginEvent(t, db, gameFact("first", "two"))

	other, err := database.Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = other.Close() })

	restarted := repository.NewPluginRepository(other.ORM())

	old := claimPlugin(t, store)

	trigger, ok := old.Trigger.(*plugins.EventTrigger)
	if !ok || old.Attempts != 1 || trigger.Event.Data["player"] != "Alex" || old.State != "running" {
		t.Fatal("invalid initial claim", old)
	}

	mismatched := old
	mismatched.ServerID = "second"

	if current, err := store.Invocation(ctx, old); err != nil || current.Digest != item.Digest {
		t.Fatal("claim did not authorize its package", err)
	}

	if _, err := store.Invocation(ctx, mismatched); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("event authorization did not bind the claimed server", err)
	}

	if next, progressed, err := restarted.Claim(ctx); err != nil || progressed || next != nil {
		t.Fatal("second worker ran the same installation", next, err)
	}

	expirePluginRun(t, db, old.ID)

	if err := store.BeforeSend(ctx, old); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("expired lease started a send", err)
	}

	work := claimPlugin(t, restarted)
	if work.ID != old.ID || work.Lease == old.Lease || work.Attempts != 2 {
		t.Fatal("interrupted work was not reclaimed", work)
	}

	if _, err := store.Finish(ctx, old, repository.PluginResult{State: plugins.RunDelivered}); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("stale worker overwrote the new lease", err)
	}

	if err := restarted.BeforeSend(ctx, work); err != nil {
		t.Fatal(err)
	}

	if err := restarted.BeforeSend(ctx, work); err != nil {
		t.Fatal("the same live attempt could not send a follow-up request", err)
	}

	expirePluginRun(t, db, work.ID)

	if err := restarted.BeforeSend(ctx, work); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("expired lease authorized another request", err)
	}

	if next, progressed, err := store.Claim(ctx); err != nil || !progressed || next != nil {
		t.Fatal("did not close interrupted send exactly once", next, err)
	}

	if err := store.Retry(ctx, item.Manifest.ID, work.ID, work.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("interrupted request was retried", err)
	}

	if got := pluginActivity(t, store, item.Manifest.ID); got[1].State != plugins.RunFailed || got[1].Error != plugins.RequestFailed ||
		got[1].CanRetry || got[1].RetryBlocked != plugins.RequestFailed || got[0].State != plugins.RunPending {
		t.Fatal("activity lost the failed send or the next pending run", got)
	}

	var ended database.PluginRun
	if err := db.ORM().Take(&ended, work.ID).Error; err != nil || ended.Payload != nil || ended.Lease != "" || ended.NextAttemptAt != 0 {
		t.Fatal("interrupted request retained work", err)
	}

	job := claimPlugin(t, store)
	if job.ID == work.ID || job.Attempts != 1 {
		t.Fatal("interrupted request displaced the next event", job)
	}

	if _, err := store.Finish(ctx, job, repository.PluginResult{State: plugins.RunDelivered}); err != nil {
		t.Fatal(err)
	}

	if next, progressed, err := restarted.Claim(ctx); err != nil || progressed || next != nil {
		t.Fatal("interrupted request re-entered the queue", next, err)
	}
}

func TestPluginRetryTargetsOnlyTheReviewedAttempt(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first"), "enabled")
	id := item.Manifest.ID

	publishPluginEvent(t, db, gameFact("first", "one"))

	fail := func() plugins.Run {
		t.Helper()

		work := claimPlugin(t, store)
		if err := store.BeforeSend(ctx, work); err != nil {
			t.Fatal(err)
		}

		if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
			t.Fatal(err)
		}

		return pluginActivity(t, store, id)[0]
	}

	first := fail()
	if err := store.Retry(ctx, "other.plugin", first.ID, first.Revision); !errors.Is(err, plugins.ErrNotFound) {
		t.Fatal("another plugin retried this attempt", err)
	}

	if err := store.Retry(ctx, id, first.ID, first.Revision); err != nil {
		t.Fatal(err)
	}

	if err := store.Retry(ctx, id, first.ID, first.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("double retry", err)
	}

	second := fail()
	if first.ID != second.ID || second.Attempts != 1 || !second.CanRetry {
		t.Fatal("expected another manual attempt of the same run", first, second)
	}

	if err := store.Retry(ctx, id, first.ID, first.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("stale retry requeued a later attempt", err)
	}

	if err := store.Retry(ctx, id, second.ID, second.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestPluginDisableFencesStorageSendAndPendingWork(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first"), "enabled")
	publishPluginEvent(t, db, gameFact("first", "safe"))

	safe := claimPlugin(t, store)
	if _, err := store.Finish(ctx, safe, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
		t.Fatal(err)
	}

	publishPluginEvent(t, db, gameFact("first", "one"))
	publishPluginEvent(t, db, gameFact("first", "two"))

	work := claimPlugin(t, store)
	if err := store.BeforeSend(ctx, work); err != nil {
		t.Fatal(err)
	}

	item = savePlugin(t, store, item, "disabled")

	activity := pluginActivity(t, store, work.PluginID)
	if activity[0].State != plugins.RunCancelled || activity[1].State != plugins.RunFailed || activity[1].RetryBlocked != plugins.RequestFailed ||
		activity[2].RetryBlocked != "plugin.enable_to_retry" {
		t.Fatal("disable lost send boundary", activity)
	}

	if err := store.Retry(ctx, safe.PluginID, safe.ID, safe.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("retry succeeded while disabled", err)
	}

	item = savePlugin(t, store, item, "enabled")
	if err := store.Retry(ctx, work.PluginID, work.ID, work.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("enabling revived an interrupted send", err)
	}

	if err := store.Retry(ctx, safe.PluginID, safe.ID, safe.Revision); err != nil {
		t.Fatal(err)
	}

	newWork := claimPlugin(t, store)
	if newWork.Generation != item.Generation || newWork.Lease == safe.Lease || newWork.ID != safe.ID {
		t.Fatal("retry not bound to fresh grant", newWork)
	}

	if err := store.PutValue(ctx, work, "key", []byte("bad")); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("old grant wrote storage", err)
	}

	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunFailed}); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("old grant completed a new attempt", err)
	}

	savePlugin(t, store, item, "disabled")

	if err := store.BeforeSend(ctx, newWork); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("disabled invocation sent data", err)
	}

	if runs := pluginActivity(t, store, work.PluginID); runs[2].State != "cancelled" {
		t.Fatal("running attempt not cancelled", runs)
	}
}

func TestPluginLiveEditKeepsUninterruptedGrants(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first", "second"), "enabled")
	publishPluginEvent(t, db, gameFact("first", "active"))
	publishPluginEvent(t, db, gameFact("second", "removed"))
	publishPluginEvent(t, db, gameFact("first", "queued"))

	active := claimPlugin(t, store)
	item.ServerIDs = []string{"first"}
	item.Settings["channel"] = "changed"
	item = savePlugin(t, store, item, "enabled")

	if _, err := store.GetValue(ctx, active, "key"); err != nil {
		t.Fatal("unaffected invocation lost storage", err)
	}

	if err := store.BeforeSend(ctx, active); err != nil {
		t.Fatal("unaffected invocation lost network access", err)
	}

	item.ServerIDs = []string{"second", "first"}
	item = savePlugin(t, store, item, "enabled")

	if _, err := store.Finish(ctx, active, repository.PluginResult{State: plugins.RunFailed, Message: "failure"}); err != nil {
		t.Fatal("unaffected send lost its lease", err)
	}

	// The save uses the revision read before the delivery finished.
	item = savePlugin(t, store, item, "enabled")
	if item.Failures != 1 || item.Error != "failure" {
		t.Fatal("live edit overwrote the delivery result", item)
	}

	queued := claimPlugin(t, store)

	current, err := store.Invocation(ctx, queued)
	if err != nil || queued.ServerID != "first" || current.Settings["channel"] != "changed" {
		t.Fatal("queued work lost its grant or used stale settings", queued, err)
	}

	if err := store.PutValue(ctx, queued, "key", []byte("value")); err != nil {
		t.Fatal("queued invocation lost storage writes", err)
	}

	history := pluginActivity(t, store, item.Manifest.ID)
	if len(history) != 3 || history[1].State != "cancelled" || !history[2].CanRetry {
		t.Fatal("removal or reordering changed unrelated work", history)
	}

	if err := store.Retry(ctx, active.PluginID, active.ID, active.Revision); err != nil {
		t.Fatal("uninterrupted grant lost retry", err)
	}
}

func TestPluginLiveRevocationFencesOldLeaseAndRetry(t *testing.T) {
	for _, sending := range []bool{false, true} {
		t.Run(fmt.Sprintf("sending=%t", sending), func(t *testing.T) {
			db, _, _ := integrationStore(t)
			ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
			item := savePlugin(t, store, installPlugin(t, store, "community.test", "first"), "enabled")
			publishPluginEvent(t, db, gameFact("first", "active"))
			work := claimPlugin(t, store)

			want := plugins.RunCancelled
			if sending {
				want = plugins.RunFailed

				if err := store.BeforeSend(ctx, work); err != nil {
					t.Fatal(err)
				}
			}

			previous := item.Generation
			item.Generation, item.ServerIDs = "removed", nil

			if revoked, err := store.Save(ctx, &item, previous); err != nil || revoked != work.Lease {
				t.Fatal("did not identify the revoked execution", revoked, err)
			}

			publishPluginEvent(t, db, gameFact("first", "unassigned"))

			item.ServerIDs = []string{"first"}
			savePlugin(t, store, item, "enabled")

			if history := pluginActivity(t, store, work.PluginID); len(history) != 1 || history[0].State != want {
				t.Fatal("incorrect delivery boundary after reassignment", history)
			}

			if _, err := store.Invocation(ctx, work); !errors.Is(err, plugins.ErrConflict) {
				t.Fatal("revoked lease read settings", err)
			}

			if err := store.BeforeSend(ctx, work); !errors.Is(err, plugins.ErrConflict) {
				t.Fatal("revoked lease sent data", err)
			}

			if err := store.PutValue(ctx, work, "key", []byte("bad")); !errors.Is(err, plugins.ErrConflict) {
				t.Fatal("revoked lease wrote storage", err)
			}

			if sending {
				if err := store.Retry(ctx, work.PluginID, work.ID, work.Revision); !errors.Is(err, plugins.ErrConflict) {
					t.Fatal("new grant revived an old delivery", err)
				}
			}

			publishPluginEvent(t, db, gameFact("first", "new"))

			if next := claimPlugin(t, store); next.ID == work.ID || next.ServerID != "first" {
				t.Fatal("new grant did not receive new work", next)
			}
		})
	}
}

func TestPluginServerDeletionReconcilesOnlyRemovedGrants(t *testing.T) {
	for _, sending := range []bool{false, true} {
		t.Run(fmt.Sprintf("sending=%t", sending), func(t *testing.T) {
			db, _, _ := integrationStore(t)
			ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
			servers := repository.NewServerRepository(db.ORM())
			item := savePlugin(t, store, installPlugin(t, store, "community.test", "first", "second"), "enabled")
			id := item.Manifest.ID

			for i := range 4 {
				publishPluginEvent(t, db, gameFact("first", fmt.Sprint(i)))

				if _, err := store.Finish(ctx, claimPlugin(t, store), repository.PluginResult{State: plugins.RunFailed, Message: "failure"}); err != nil {
					t.Fatal(err)
				}
			}

			publishPluginEvent(t, db, gameFact("first", "active"))
			work := claimPlugin(t, store)

			for range 2 {
				expirePluginRun(t, db, work.ID)
				work = claimPlugin(t, store)
			}

			want := plugins.RunCancelled
			if sending {
				want = plugins.RunFailed

				if err := store.BeforeSend(ctx, work); err != nil {
					t.Fatal(err)
				}
			}

			expirePluginRun(t, db, work.ID)

			rows := make([]database.PluginRun, 255)
			for i := range rows {
				rows[i] = database.PluginRun{PluginID: id, ServerID: "first", EventID: fmt.Sprint(i), State: "pending"}
			}

			if err := db.ORM().CreateInBatches(&rows, 50).Error; err != nil {
				t.Fatal(err)
			}

			if err := servers.BeginDeletion(ctx, "first"); err != nil {
				t.Fatal(err)
			}

			current, err := store.Get(ctx, id)
			if err != nil || current.Generation == item.Generation || len(current.ServerIDs) != 1 || current.ServerIDs[0] != "second" {
				t.Fatal("scope change did not invalidate the reviewed revision", current, err)
			}

			old := item.Generation
			item.Generation = "stale"

			if _, err := store.Save(ctx, &item, old); !errors.Is(err, plugins.ErrConflict) {
				t.Fatal("stale settings did not conflict", err)
			}

			var attempt database.PluginRun
			if err := db.ORM().Take(&attempt, work.ID).Error; err != nil || attempt.State != want || attempt.Lease != "" || attempt.Payload != nil || (attempt.Error == plugins.RequestFailed) != sending {
				t.Fatal("incorrect revoked delivery outcome", attempt.State, err)
			}

			publishPluginEvent(t, db, gameFact("second", "unaffected"))

			if job := claimPlugin(t, store); job.ServerID != "second" {
				t.Fatal("removed backlog blocked a current grant", job)
			}

			if err := servers.BeginDeletion(ctx, "first"); err != nil {
				t.Fatal(err)
			}

			if err := servers.Delete(ctx, "first"); err != nil {
				t.Fatal(err)
			}

			after, err := store.Get(ctx, id)
			if err != nil || after.Generation != current.Generation || after.Failures != 4 || after.State != "enabled" {
				t.Fatal("retrying deletion changed an unrelated grant or failure count", after, err)
			}
		})
	}
}

func TestPluginDirectServerDeleteRevokesActiveGrant(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first", "second"), "enabled")
	publishPluginEvent(t, db, gameFact("second", "sending"))

	work := claimPlugin(t, store)
	if err := store.BeforeSend(ctx, work); err != nil {
		t.Fatal(err)
	}

	publishPluginEvent(t, db, gameFact("second", "queued"))
	publishPluginEvent(t, db, gameFact("first", "retained"))

	// Cancelling a copy removes the destination without calling BeginDeletion.
	if err := repository.NewServerRepository(db.ORM()).Delete(ctx, "second"); err != nil {
		t.Fatal(err)
	}

	current, err := store.Get(ctx, work.PluginID)
	if err != nil || current.Generation == item.Generation || len(current.ServerIDs) != 1 || current.ServerIDs[0] != "first" {
		t.Fatal("direct deletion did not invalidate the reviewed scope", current, err)
	}

	runs := pluginActivity(t, store, work.PluginID)
	if len(runs) != 3 || runs[0].State != "pending" || runs[1].State != "cancelled" || runs[2].State != plugins.RunFailed || runs[2].Error != plugins.RequestFailed {
		t.Fatal("direct deletion lost the send boundary or cancelled retained work", runs)
	}

	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunDelivered}); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("revoked worker overwrote a failed send", err)
	}

	if next := claimPlugin(t, store); next.ServerID != "first" {
		t.Fatal("retained grant could not run", next)
	}
}

func TestPluginServerRemovalRevokesCurrentAndFutureWork(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "second"), "enabled")
	publishPluginEvent(t, db, gameFact("second", "one"))
	publishPluginEvent(t, db, gameFact("second", "two"))
	work := claimPlugin(t, store)

	var server database.Server
	if err := db.ORM().Where("id = ?", "second").Take(&server).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Delete(&server).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(&server).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.BeforeSend(ctx, work); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("deleted server grant survived recreation", err)
	}

	if _, err := store.GetValue(ctx, work, "any"); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("storage readable after revocation", err)
	}

	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunFailed}); err != nil {
		t.Fatal(err)
	}

	publishPluginEvent(t, db, gameFact("second", "new"))

	if got, progressed, err := store.Claim(ctx); err != nil || !progressed || got != nil {
		t.Fatal("did not drain the revoked grant", got, err)
	}

	if got, progressed, err := store.Claim(ctx); err != nil || progressed || got != nil {
		t.Fatal("empty queue should become idle after cancellation", got, err)
	}

	item, err := store.Get(ctx, item.Manifest.ID)
	if err != nil || len(item.ServerIDs) != 0 || len(pluginActivity(t, store, work.PluginID)) != 2 {
		t.Fatal("reused server inherited subscription", item, err)
	}

	item = savePlugin(t, store, item, "disabled")
	item.ServerIDs = []string{"second"}
	item = savePlugin(t, store, item, "disabled")
	savePlugin(t, store, item, "enabled")

	if err := store.Retry(ctx, work.PluginID, work.ID, work.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("delivered original server event under a different grant", err)
	}

	if got := pluginActivity(t, store, work.PluginID); got[1].CanRetry {
		t.Fatal("activity offered retry for another server's grant", got)
	}
}

func TestPluginRetryEligibilityTracksTriggerAndCapacity(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first"), "enabled")
	id := item.Manifest.ID

	later := time.Now().Add(time.Hour).Unix()
	rows := make([]database.PluginRun, 255)

	for i := range rows {
		rows[i] = database.PluginRun{PluginID: id, ServerID: "first", EventID: fmt.Sprint(i), State: plugins.RunPending, NextAttemptAt: later}
	}

	if err := db.ORM().CreateInBatches(&rows, 50).Error; err != nil {
		t.Fatal(err)
	}

	publishPluginEvent(t, db, gameFact("first", "retry"))
	work := claimPlugin(t, store)

	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunFailed, Message: "failure"}); err != nil {
		t.Fatal(err)
	}

	if run := pluginActivity(t, store, id)[0]; !run.CanRetry || run.RetryBlocked != "" {
		t.Fatal("available slot did not permit retry", run)
	}

	publishPluginEvent(t, db, gameFact("first", "last-slot"))

	if run := pluginActivity(t, store, id)[1]; run.CanRetry || run.RetryBlocked != "plugin.queue_full" {
		t.Fatal("full queue advertised retry", run)
	}

	if err := store.Retry(ctx, id, work.ID, work.Revision); !errors.Is(err, plugins.ErrQueueFull) {
		t.Fatal("capacity changed after review", err)
	}

	last := claimPlugin(t, store)
	if err := store.BeforeSend(ctx, last); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Finish(ctx, last, repository.PluginResult{State: plugins.RunFailed, Message: plugins.RequestFailed, Retry: true}); err != nil {
		t.Fatal(err)
	}

	runs := pluginActivity(t, store, id)
	if runs[0].State != plugins.RunFailed || runs[0].CanRetry || runs[0].RetryBlocked != plugins.RequestFailed || !runs[1].CanRetry || runs[1].RetryBlocked != "" {
		t.Fatal("unsafe failure was requeued or did not release capacity", runs[:2])
	}

	if err := store.Retry(ctx, id, last.ID, last.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("unsafe failure permitted manual replay", err)
	}

	if err := db.ORM().Model(&database.PluginRun{}).Where("id = ?", work.ID).Update("payload", []byte(`{}`)).Error; err != nil {
		t.Fatal(err)
	}

	if run := pluginActivity(t, store, id)[1]; run.CanRetry || run.RetryBlocked != "plugin.stale_run" {
		t.Fatal("unrecoverable trigger advertised retry", run)
	}

	if err := store.Retry(ctx, id, work.ID, work.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("unrecoverable trigger was retried", err)
	}
}

func TestPluginBackoffAndAutomaticSuspension(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first"), "enabled")
	publishPluginEvent(t, db, gameFact("first", "retry"))

	for attempt := 1; attempt <= 3; attempt++ {
		job := claimPlugin(t, store)
		if job.Attempts != attempt {
			t.Fatal("attempt counter not persisted", job)
		}

		if suspended, err := store.Finish(ctx, job, repository.PluginResult{State: plugins.RunFailed, Message: "temporary failure", Retry: true}); err != nil || suspended {
			t.Fatal(suspended, err)
		}

		if got, progressed, err := store.Claim(ctx); err != nil || progressed || got != nil {
			t.Fatal("backoff not honored", got, err)
		}

		expirePluginRun(t, db, job.ID)
	}

	status, err := store.Get(ctx, item.Manifest.ID)
	if err != nil || status.Failures != 1 || pluginActivity(t, store, item.Manifest.ID)[0].State != "failed" {
		t.Fatal("retry exhaustion not counted once", status, err)
	}

	for i := range 7 {
		publishPluginEvent(t, db, gameFact("first", fmt.Sprint(i)))
	}

	for i := range 6 {
		job := claimPlugin(t, store)

		result := plugins.RunFailed
		if i == 0 {
			result = "delivered"
		}

		if suspended, err := store.Finish(ctx, job, repository.PluginResult{State: result, Message: "failure"}); err != nil || suspended != (i == 5) {
			t.Fatal("suspension ignored consecutive failures", i, suspended, err)
		}
	}

	status, err = store.Get(ctx, item.Manifest.ID)
	if err != nil || status.State != "faulted" || status.Generation == item.Generation || status.Failures != 5 {
		t.Fatal("suspension did not fence the plugin", status, err)
	}

	if got, progressed, err := store.Claim(ctx); err != nil || progressed || got != nil || pluginActivity(t, store, item.Manifest.ID)[0].State != "cancelled" {
		t.Fatal("suspended plugin kept running", got, err)
	}
}

func TestPluginRecoveredFailureSuspendsOnce(t *testing.T) {
	for _, message := range []string{plugins.RequestFailed, "plugin.execution_failed"} {
		t.Run(message, func(t *testing.T) {
			db, _, _ := integrationStore(t)
			ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())

			if err := db.ORM().Create(&database.User{ID: 1, Username: "admin", RoleID: database.AdminRole, CredentialVersion: 1}).Error; err != nil {
				t.Fatal(err)
			}

			item := savePlugin(t, store, installPlugin(t, store, "community.test", "first"), "enabled")

			for i := range 4 {
				publishPluginEvent(t, db, gameFact("first", fmt.Sprint(i)))

				if _, err := store.Finish(ctx, claimPlugin(t, store), repository.PluginResult{State: plugins.RunFailed, Message: "failure"}); err != nil {
					t.Fatal(err)
				}
			}

			publishPluginEvent(t, db, gameFact("first", "interrupted"))

			work := claimPlugin(t, store)
			if message == plugins.RequestFailed {
				if err := store.BeforeSend(ctx, work); err != nil {
					t.Fatal(err)
				}
			} else {
				for range 2 {
					expirePluginRun(t, db, work.ID)
					work = claimPlugin(t, store)
				}
			}

			publishPluginEvent(t, db, gameFact("first", "pending"))
			expirePluginRun(t, db, work.ID)

			// Recovery must remain retryable if the suspension notice cannot commit.
			failure := errors.New("inbox unavailable")

			if err := db.ORM().Callback().Create().Before("gorm:create").Register("test:suspension", func(tx *gorm.DB) {
				if tx.Statement.Table == "notification_recipients" {
					_ = tx.AddError(failure)
				}
			}); err != nil {
				t.Fatal(err)
			}

			if _, _, err := store.Claim(ctx); !errors.Is(err, failure) {
				t.Fatal("recovery lost notification error", err)
			}

			if err := db.ORM().Callback().Create().Remove("test:suspension"); err != nil {
				t.Fatal(err)
			}

			if current, err := store.Get(ctx, item.Manifest.ID); err != nil || current.State != plugins.Enabled || current.Failures != 4 {
				t.Fatal("suspension committed without its notification", current, err)
			}

			for i := range 2 {
				if next, progressed, err := store.Claim(ctx); err != nil || progressed != (i == 0) || next != nil {
					t.Fatal("expected one recovery followed by an idle queue", next, progressed, err)
				}
			}

			status, err := store.Get(ctx, item.Manifest.ID)
			if err != nil || status.State != "faulted" || status.Failures != 5 || status.Error != message {
				t.Fatal("recovery did not suspend the plugin", status, err)
			}

			runs := pluginActivity(t, store, item.Manifest.ID)
			if len(runs) != 6 || runs[0].State != "cancelled" || runs[1].State != plugins.RunFailed || runs[1].Error != message {
				t.Fatal("lost interrupted delivery outcome", runs)
			}

			notices, err := repository.NewNotificationRepository(db.ORM()).Page(ctx, repository.NotificationAccess{UserID: 1, Admin: true}, false, pagination.Request{Page: 1, Size: pagination.DefaultSize})
			if err != nil || len(notices.Items) != 1 || notices.Items[0].Message.Name != item.Manifest.ID {
				t.Fatal("expected one suspension notice", notices, err)
			}
		})
	}
}

func TestPluginStorageWriteFencesRecoveryAndRevocation(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	item := savePlugin(t, store, installPlugin(t, store, "community.test", "first"), plugins.Enabled)
	publishPluginEvent(t, db, gameFact("first", "store"))

	work := claimPlugin(t, store)
	failure := errors.New("write failed")

	if err := db.ORM().Callback().Create().After("gorm:create").Register("test:reject-storage", func(tx *gorm.DB) {
		if tx.Statement.Table == "plugin_values" {
			_ = tx.AddError(failure)
		}
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.PutValue(ctx, work, "count", []byte("1")); !errors.Is(err, failure) {
		t.Fatal("expected storage rollback", err)
	}

	if err := db.ORM().Callback().Create().Remove("test:reject-storage"); err != nil {
		t.Fatal(err)
	}

	expirePluginRun(t, db, work.ID)

	reclaimed := claimPlugin(t, store)
	if value, err := store.GetValue(ctx, reclaimed, "count"); err != nil || value != nil || reclaimed.ID != work.ID {
		t.Fatal("failed write escaped rollback or blocked recovery", value, err)
	}

	if err := store.PutValue(ctx, reclaimed, "count", []byte("1")); err != nil {
		t.Fatal(err)
	}

	expirePluginRun(t, db, reclaimed.ID)

	if next, progressed, err := store.Claim(ctx); err != nil || !progressed || next != nil {
		t.Fatal("recovery repeated a committed storage write", next, err)
	}

	if err := store.Retry(ctx, reclaimed.PluginID, reclaimed.ID, reclaimed.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("manual retry could repeat a storage write", err)
	}

	publishPluginEvent(t, db, gameFact("first", "delete"))

	remove := claimPlugin(t, store)
	if value, err := store.GetValue(ctx, remove, "count"); err != nil || string(value) != "1" {
		t.Fatal("recovery lost the committed value", value, err)
	}

	if err := store.PutValue(ctx, remove, "count", nil); err != nil {
		t.Fatal(err)
	}

	savePlugin(t, store, item, plugins.Disabled)

	for _, run := range pluginActivity(t, store, item.Manifest.ID) {
		if run.State != plugins.RunFailed || run.Error != plugins.RequestFailed || run.CanRetry {
			t.Fatal("interrupted write or deletion did not fail permanently", run)
		}
	}
}

func TestPluginStorageIsolationAndQuotaReplacement(t *testing.T) {
	db, _, _ := integrationStore(t)

	ctx, store := t.Context(), repository.NewPluginRepository(db.ORM())
	for _, id := range []string{"community.one", "community.two"} {
		savePlugin(t, store, installPlugin(t, store, id, "first"), "enabled")
	}

	publishPluginEvent(t, db, gameFact("first", "one"))

	first, second := claimPlugin(t, store), claimPlugin(t, store)
	if first.PluginID == second.PluginID {
		t.Fatal("per-plugin lease failed")
	}

	if err := store.PutValue(ctx, first, "key", []byte("private")); err != nil {
		t.Fatal(err)
	}

	if v, err := store.GetValue(ctx, second, "key"); err != nil || v != nil {
		t.Fatal("storage was shared across plugins", v, err)
	}

	forged := second

	forged.PluginID = first.PluginID
	if _, err := store.GetValue(ctx, forged, "key"); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("lease was transferable", err)
	}

	if err := store.PutValue(ctx, first, "key", nil); err != nil {
		t.Fatal(err)
	}

	if v, err := store.GetValue(ctx, first, "key"); err != nil || v != nil {
		t.Fatal("delete left a readable value", v, err)
	}

	for _, key := range []string{"", "bad\x00key", strings.Repeat("x", 129)} {
		if err := store.PutValue(ctx, first, key, []byte("bad")); !errors.Is(err, plugins.ErrInvalid) {
			t.Fatal("invalid key accepted", err)
		}
	}

	if err := store.PutValue(ctx, first, "key", make([]byte, 65537)); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("oversize value accepted", err)
	}

	for _, limit := range []struct {
		work        plugins.Work
		count, size int
	}{{first, 160, 65536}, {second, 1024, 1}} {
		value := bytes.Repeat([]byte{17}, limit.size)

		seed := make([]database.PluginValue, limit.count)
		for i := range seed {
			seed[i] = database.PluginValue{PluginID: limit.work.PluginID, Key: fmt.Sprint(i), Size: limit.size, Value: value}
		}

		if err := db.ORM().CreateInBatches(&seed, 50).Error; err != nil {
			t.Fatal(err)
		}

		if err := store.PutValue(ctx, limit.work, "another", []byte{1}); !errors.Is(err, plugins.ErrInvalid) {
			t.Fatal("exceeded quota", limit.count, err)
		}

		if err := store.PutValue(ctx, limit.work, "1", []byte{0}); err != nil {
			t.Fatal("replacement at capacity failed", limit.count, err)
		}

		if v, err := store.GetValue(ctx, limit.work, "1"); err != nil || !bytes.Equal(v, []byte{0}) {
			t.Fatal("replacement lost binary value", v, err)
		}
	}
}
