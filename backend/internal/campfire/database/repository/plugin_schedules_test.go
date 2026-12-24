package repository_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/limits"

	"gorm.io/gorm"
)

func actionSchedule(t *testing.T) (*database.Database, *repository.PluginRepository, *repository.ActivityRepository, database.Schedule) {
	t.Helper()

	db, _, _ := integrationStore(t)

	admin := database.User{Username: "scheduler", RoleID: database.AdminRole}
	if err := db.ORM().Create(&admin).Error; err != nil {
		t.Fatal(err)
	}

	store := repository.NewPluginRepository(db.ORM())

	item := plugins.Installation{
		Manifest: plugins.Manifest{ID: "test.digest", Name: "Digest", Version: "1.0.0", Permissions: []string{"http", "storage"},
			Actions: []plugins.Action{
				{ID: "report", Name: "Report", Triggers: []plugins.ActionMode{plugins.ActionSchedule, plugins.ActionManual}},
				{ID: "poll", Name: "Poll", Triggers: []plugins.ActionMode{plugins.ActionSchedule}},
				{ID: "test", Name: "Test", Triggers: []plugins.ActionMode{plugins.ActionManual}},
			}},
		Digest: "digest", ModuleDigest: "module", Generation: "initial", State: plugins.Installed, ServerIDs: []string{"first"},
	}
	if err := store.Create(t.Context(), item); err != nil {
		t.Fatal(err)
	}

	savePlugin(t, store, item, plugins.Enabled)

	activity := repository.NewActivityRepository(db.ORM())

	def := database.Schedule{ID: "daily", Name: "Daily", ServerID: "first", Action: database.ScheduleActionPlugin, RunAsUserID: admin.ID,
		PluginID: item.Manifest.ID, PluginAction: "report", PluginDigest: item.Digest, Enabled: true,
		TimeZone: "UTC", CronExpression: "0 8 * * *", NextRunAt: time.Now().Add(-7 * limits.Day).Unix()}
	if err := activity.SaveSchedule(t.Context(), &def, true); err != nil {
		t.Fatal(err)
	}

	return db, store, activity, def
}

func TestPluginScheduleMissedIntervalsOverlapAndRestart(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx, now := t.Context(), time.Now()

	run, err := activity.ClaimSchedule(ctx, def.ID, now, nil)
	if err != nil || run.State != execution.Running || run.PluginAction != "report" {
		t.Fatal("claimed execution", run, err)
	}

	next, err := activity.Schedule(ctx, def.ID)
	if err != nil || next.Revision != def.Revision || next.NextRunAt <= now.Unix() || next.NextRunAt > now.Add(limits.Day).Unix() {
		t.Fatal("missed intervals were not coalesced", next, err)
	}

	dueAt := time.Unix(next.NextRunAt, 0)
	if due, err := activity.Due(ctx, dueAt); err != nil || len(due) != 0 {
		t.Fatal("busy schedule was polled for another claim", due, err)
	}

	actor := &repository.ScheduleActor{UserID: def.RunAsUserID, Revision: def.Revision}
	if _, err := activity.ClaimSchedule(ctx, def.ID, now, actor); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatal("overlapping Run now", err)
	}

	if pending, err := activity.Pending(ctx); err != nil || len(pending) != 0 {
		t.Fatal("plugin leaked into Spark observation", pending, err)
	}

	if err := activity.Recover(ctx, now); err != nil {
		t.Fatal(err)
	}

	first := claimPlugin(t, store)

	trigger, ok := first.Trigger.(*plugins.ActionTrigger)
	if !ok || trigger.Mode != plugins.ActionSchedule || trigger.ScheduleID != def.ID || trigger.RunID != run.ID || trigger.ActionID != "report" {
		t.Fatal("wrong invocation", first)
	}

	if _, err := store.Finish(ctx, first, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.temporary_failure", Retry: true}); err != nil {
		t.Fatal(err)
	}

	if live, err := activity.Run(ctx, run.ID); err != nil || live.State != execution.Running {
		t.Fatal("restart or retry closed a live execution", live, err)
	}

	expirePluginRun(t, db, first.ID)

	second := claimPlugin(t, store)
	if second.EventID != first.EventID || second.ID != first.ID || second.Attempts != 2 {
		t.Fatal("retry lost occurrence identity", second)
	}

	if _, err := store.Finish(ctx, second, repository.PluginResult{State: plugins.RunDelivered}); err != nil {
		t.Fatal(err)
	}

	if done, err := activity.Run(ctx, run.ID); err != nil || done.State != execution.Succeeded || done.FinishedAt == 0 {
		t.Fatal("completion not reconciled", done, err)
	}

	if _, err := activity.ClaimSchedule(ctx, def.ID, now, nil); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatal("missed occurrence replayed", err)
	}

	if due, err := activity.Due(ctx, dueAt); err != nil || len(due) != 1 || due[0].ID != def.ID {
		t.Fatal("completed attempt blocked the next occurrence", due, err)
	}

	manual, err := activity.ClaimSchedule(ctx, def.ID, now, actor)
	if err != nil {
		t.Fatal(err)
	}

	work := claimPlugin(t, store)
	if work.Type != "manual.report" || work.EventID != "action:"+manual.ID {
		t.Fatal("Run now did not use manual authority", work)
	}

	if err := store.BeforeSend(ctx, work); err != nil {
		t.Fatal(err)
	}

	expirePluginRun(t, db, work.ID)

	if got, progressed, err := store.Claim(ctx); err != nil || got != nil || !progressed {
		t.Fatal("expired send replayed", got, err)
	}

	if ended, err := activity.Run(ctx, manual.ID); err != nil || ended.State != execution.Failed || ended.Message != plugins.RequestFailed {
		t.Fatal("expired send did not fail execution", ended, err)
	}
}

func TestPluginScheduleRollbackAndRetryAuthority(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx := t.Context()
	failure := errors.New("execution history unavailable")

	if err := db.ORM().Callback().Create().Before("gorm:create").Register("test:history", func(tx *gorm.DB) {
		if tx.Statement.Table == "schedule_runs" || tx.Statement.Table == "audit_events" {
			_ = tx.AddError(failure)
		}
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), nil); !errors.Is(err, failure) {
		t.Fatal("expected rejected history write", err)
	}

	if got, progressed, err := store.Claim(ctx); err != nil || progressed || got != nil {
		t.Fatal("orphaned action after scheduler rollback", got, err)
	}

	if err := db.ORM().Callback().Create().Remove("test:history"); err != nil {
		t.Fatal(err)
	}

	run, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), nil)
	if err != nil {
		t.Fatal("rolled back occurrence was lost", err)
	}

	work := claimPlugin(t, store)
	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
		t.Fatal(err)
	}

	if stored, err := activity.Run(ctx, run.ID); err != nil || stored.State != execution.Failed {
		t.Fatal("history did not reflect plugin failure", stored, err)
	}

	if runs := pluginActivity(t, store, def.PluginID); len(runs) != 1 || !runs[0].CanRetry {
		t.Fatal("confirmed failure could not be retried", runs)
	}

	if err := db.ORM().Model(&database.User{}).Where("id = ?", def.RunAsUserID).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.Retry(ctx, work.PluginID, work.ID, work.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("retry bypassed owner revocation", err)
	}
}

func TestPluginDirectActionsLoseAuthorityOnOwnershipTransfer(t *testing.T) {
	db, store, _, def := actionSchedule(t)
	ctx := t.Context()

	owner := database.User{Username: "owner", RoleID: database.UserRole}
	if err := db.ORM().Create(&owner).Error; err != nil {
		t.Fatal(err)
	}

	access := repository.NewAccessRepository(db.ORM())
	if err := access.TransferOwner(ctx, def.ServerID, owner.ID); err != nil {
		t.Fatal(err)
	}

	options, err := store.ManualActions(ctx, def.ServerID, owner.ID)
	if err != nil || len(options) != 1 || len(options[0].Actions) != 2 {
		t.Fatal("owner could not discover the direct actions", options, err)
	}

	for range 3 {
		if _, err := store.RunAction(ctx, def.PluginID, options[0].Revision, def.ServerID, "report", owner.ID); err != nil {
			t.Fatal(err)
		}
	}

	failed := claimPlugin(t, store)
	if _, err := store.Finish(ctx, failed, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
		t.Fatal(err)
	}

	active := claimPlugin(t, store)
	if _, err := store.Invocation(ctx, active); err != nil {
		t.Fatal(err)
	}

	if err := access.TransferOwner(ctx, def.ServerID, def.RunAsUserID); err != nil {
		t.Fatal(err)
	}

	if err := store.BeforeSend(ctx, active); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("lost server access still allowed an HTTP request", err)
	}

	if err := store.PutValue(ctx, active, "key", []byte("value")); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("lost server access still allowed a storage write", err)
	}

	if _, err := store.Finish(ctx, active, repository.PluginResult{State: plugins.RunCancelled}); err != nil {
		t.Fatal(err)
	}

	if err := store.Retry(ctx, failed.PluginID, failed.ID, failed.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("retry bypassed original caller access", err)
	}

	if work, progressed, err := store.Claim(ctx); err != nil || !progressed || work != nil {
		t.Fatal("pending work survived loss of ownership", work, progressed, err)
	}

	runs := pluginActivity(t, store, def.PluginID)
	if len(runs) != 3 || runs[0].State != plugins.RunCancelled || runs[1].State != plugins.RunCancelled || runs[2].CanRetry {
		t.Fatal("unexpected history after revoking access", runs)
	}
}

func TestPluginScheduleRevokesActorBetweenRequests(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx := t.Context()

	// An owner can still invoke this action directly after losing admin
	// access, but cannot continue a scheduled invocation.
	if err := db.ORM().Model(&database.Server{}).Where("id = ?", def.ServerID).Update("owner_user_id", def.RunAsUserID).Error; err != nil {
		t.Fatal(err)
	}

	run, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}

	work := claimPlugin(t, store)
	if err := store.BeforeSend(ctx, work); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.User{}).Where("id = ?", def.RunAsUserID).Update("role_id", database.UserRole).Error; err != nil {
		t.Fatal(err)
	}

	if err := store.BeforeSend(ctx, work); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("a prior send bypassed actor demotion", err)
	}

	if _, err := store.Finish(ctx, work, repository.PluginResult{State: plugins.RunCancelled}); err != nil {
		t.Fatal(err)
	}

	if ended, err := activity.Run(ctx, run.ID); err != nil || ended.State != execution.Failed || ended.Message != plugins.RequestFailed {
		t.Fatal("cancellation after sending hid a failed request", ended, err)
	}

	if got := pluginActivity(t, store, def.PluginID)[0]; got.State != plugins.RunFailed || got.Error != plugins.RequestFailed || got.CanRetry {
		t.Fatal("partially executed action was not terminal", got)
	}
}

func TestPluginScheduleRevokesActorBeforeDispatchAndSend(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx := t.Context()

	run, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}

	work := claimPlugin(t, store)
	if err := db.ORM().Model(&database.User{}).Where("id = ?", def.RunAsUserID).Update("role_id", database.UserRole).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := store.Invocation(ctx, work); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("credentials readable after demotion", err)
	}

	if err := store.BeforeSend(ctx, work); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("demoted administrator authorized send", err)
	}

	if err := store.PutValue(ctx, work, "report", []byte("data")); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("demoted administrator authorized write", err)
	}

	expirePluginRun(t, db, work.ID)

	if got, progressed, err := store.Claim(ctx); err != nil || got != nil || !progressed {
		t.Fatal("lost authority did not cancel outstanding work", got, err)
	}

	if stopped, err := activity.Run(ctx, run.ID); err != nil || stopped.State != execution.Cancelled {
		t.Fatal("schedule remained live after authority was revoked", stopped, err)
	}

	skipped, err := activity.ClaimSchedule(ctx, def.ID, time.Now().Add(25*time.Hour), nil)
	if err != nil || skipped.State != execution.Skipped || skipped.Message != "plugin.schedule_unavailable" {
		t.Fatal("revoked scheduler consumed work", skipped, err)
	}

	if saved, err := activity.Schedule(ctx, def.ID); err != nil || saved.Enabled {
		t.Fatal("revoked scheduler remained enabled", saved, err)
	}
}

func TestPluginScheduleStaleRequestCannotMutateOrClaim(t *testing.T) {
	_, store, activity, def := actionSchedule(t)
	ctx := t.Context()
	stale := def
	actor := repository.ScheduleActor{UserID: stale.RunAsUserID, Revision: stale.Revision}

	def.Enabled = false
	if err := activity.SaveSchedule(ctx, &def, false); err != nil {
		t.Fatal(err)
	}

	if err := activity.SaveSchedule(ctx, &stale, false); !errors.Is(err, repository.ErrScheduleChanged) {
		t.Fatal("stale edit", err)
	}

	if _, err := activity.SetScheduleEnabled(ctx, def.ID, true, actor); !errors.Is(err, repository.ErrScheduleChanged) {
		t.Fatal("stale enable", err)
	}

	if _, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), &actor); !errors.Is(err, repository.ErrScheduleChanged) {
		t.Fatal("stale claim", err)
	}

	if err := activity.DeleteSchedule(ctx, def.ID, actor.Revision); !errors.Is(err, repository.ErrScheduleChanged) {
		t.Fatal("stale delete", err)
	}

	if work, progressed, err := store.Claim(ctx); err != nil || work != nil || progressed {
		t.Fatal("stale request queued work", work, err)
	}

	actor.Revision = def.Revision

	saved, err := activity.SetScheduleEnabled(ctx, def.ID, false, actor)
	if err != nil || saved.Revision != def.Revision || saved.Enabled {
		t.Fatal("no-op toggle invalidated reviewed definition", saved, err)
	}
}

func TestPluginSchedulePauseAndPackageReplacement(t *testing.T) {
	_, store, activity, def := actionSchedule(t)
	ctx := t.Context()

	item, err := store.Get(ctx, def.PluginID)
	if err != nil {
		t.Fatal(err)
	}

	for _, action := range []string{"test", "unknown"} {
		other := def

		other.PluginAction = action
		if err := activity.SaveSchedule(ctx, &other, false); !errors.Is(err, plugins.ErrConflict) {
			t.Fatal("scheduled undeclared mode", action, err)
		}
	}

	def.PluginAction = "poll"
	if err := activity.SaveSchedule(ctx, &def, false); err != nil || def.PluginManual {
		t.Fatal("schedule-only edit", def, err)
	}

	actor := repository.ScheduleActor{UserID: def.RunAsUserID, Revision: def.Revision}
	if _, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), &actor); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("Run now bypassed manual trigger", err)
	}

	run, err := activity.ClaimSchedule(ctx, def.ID, time.Now(), nil)
	if err != nil {
		t.Fatal("declined Run now consumed occurrence", err)
	}

	item.ServerIDs = []string{"second"}

	item = savePlugin(t, store, item, plugins.Enabled)

	saved, err := activity.Schedule(ctx, def.ID)
	if err != nil || saved.Enabled || saved.Revision == def.Revision {
		t.Fatal("unassigned schedule was not paused and invalidated", saved, err)
	}

	if stopped, err := activity.Run(ctx, run.ID); err != nil || stopped.State != execution.Cancelled {
		t.Fatal("revocation left a running execution", stopped, err)
	}

	item = savePlugin(t, store, item, plugins.Disabled)
	item.Digest, item.ModuleDigest, item.Manifest.Version = "new", "new module", "2.0.0"
	item.ServerIDs = []string{"first"}
	item = savePlugin(t, store, item, plugins.Disabled)

	item = savePlugin(t, store, item, plugins.Enabled)

	actor.Revision = saved.Revision
	if _, err := activity.SetScheduleEnabled(ctx, def.ID, true, actor); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("replacement silently inherited a schedule", err)
	}

	def.Revision, def.PluginDigest = saved.Revision, item.Digest
	if err := activity.SaveSchedule(ctx, &def, false); err != nil {
		t.Fatal(err)
	}

	item = savePlugin(t, store, item, plugins.Disabled)
	if err := store.Remove(ctx, item.Manifest.ID, item.Generation); err != nil {
		t.Fatal(err)
	}

	if _, err := activity.Schedule(ctx, def.ID); !errors.Is(err, repository.ErrAccessNotFound) {
		t.Fatal("removed installation left a reusable definition", err)
	}

	if history, err := activity.Run(ctx, run.ID); err != nil || history.PluginDigest != "digest" || history.PluginAction != "poll" {
		t.Fatal("package replacement rewrote history", history, err)
	}
}

func TestPluginScheduleManualAvailabilityTracksLiveGrantAndPackage(t *testing.T) {
	_, store, activity, def := actionSchedule(t)
	ctx := t.Context()

	item, err := store.Get(ctx, def.PluginID)
	if err != nil {
		t.Fatal(err)
	}

	check := func(unavailable bool) {
		t.Helper()

		items, err := activity.Schedules(ctx, repository.ScheduleAccess{AllServers: true, IncludePlugins: true}, def.ServerID)
		if err != nil || len(items) != 1 || items[0].Enabled || !items[0].PluginManual || items[0].PluginUnavailable != unavailable {
			t.Fatal("unexpected availability of paused manual action", items, err)
		}
	}

	item = savePlugin(t, store, item, plugins.Disabled)

	check(true)

	item = savePlugin(t, store, item, plugins.Enabled)

	check(false)

	item.ServerIDs = []string{"second"}
	item = savePlugin(t, store, item, plugins.Enabled)

	check(true)

	item.ServerIDs = []string{"first"}
	item = savePlugin(t, store, item, plugins.Enabled)

	check(false)

	item = savePlugin(t, store, item, plugins.Disabled)
	item.Digest, item.ModuleDigest, item.Manifest.Version = "new", "new module", "2.0.0"
	item = savePlugin(t, store, item, plugins.Disabled)
	savePlugin(t, store, item, plugins.Enabled)
	check(true)
}

func TestPluginScheduleFullQueueConsumesOnlyAutomaticOccurrence(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx := t.Context()

	rows := make([]database.PluginRun, 256)
	for i := range rows {
		rows[i] = database.PluginRun{PluginID: def.PluginID, ServerID: def.ServerID, EventID: fmt.Sprint(i), State: plugins.RunPending}
	}

	if err := db.ORM().CreateInBatches(rows, 32).Error; err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	actor := &repository.ScheduleActor{UserID: def.RunAsUserID, Revision: def.Revision}
	if _, err := activity.ClaimSchedule(ctx, def.ID, now, actor); !errors.Is(err, plugins.ErrQueueFull) {
		t.Fatal("Run now did not reject full queue", err)
	}

	run, err := activity.ClaimSchedule(ctx, def.ID, now, nil)
	if err != nil || run.State != execution.Skipped || run.Message != "plugin.queue_full" {
		t.Fatal("full queue not recorded", run, err)
	}

	if next, err := activity.Schedule(ctx, def.ID); err != nil || !next.Enabled || next.NextRunAt <= now.Unix() {
		t.Fatal("full queue caused a busy loop or disabled future work", next, err)
	}

	if got := pluginActivity(t, store, def.PluginID); got[0].ID != rows[len(rows)-1].ID || got[0].State != plugins.RunPending {
		t.Fatal("evicted pending work to schedule action")
	}
}
