package repository_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
)

func queueRevocationSchedule(t *testing.T, activity *repository.ActivityRepository, def database.Schedule, id string) {
	t.Helper()

	def.ID = id
	if err := activity.SaveSchedule(t.Context(), &def, true); err != nil {
		t.Fatal(err)
	}

	if _, err := activity.ClaimSchedule(t.Context(), id, time.Now().Add(-time.Minute), nil); err != nil {
		t.Fatal(err)
	}
}

// Claim the second occurrence ahead of the first one's backoff, without
// depending on the test finishing before the retry becomes due.
func revocationPair(t *testing.T, store *repository.PluginRepository, activity *repository.ActivityRepository, def database.Schedule) (plugins.Work, plugins.Work) {
	t.Helper()

	ctx := t.Context()

	queueRevocationSchedule(t, activity, def, "backoff")

	pending := claimPlugin(t, store)
	if _, err := store.Finish(ctx, pending, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.temporary_failure", Retry: true}); err != nil {
		t.Fatal(err)
	}

	queueRevocationSchedule(t, activity, def, "sending")

	sending := claimPlugin(t, store)
	if err := store.BeforeSend(ctx, sending); err != nil {
		t.Fatal(err)
	}

	return pending, sending
}

func TestPluginRevocationBatchesLinkedExecutions(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx := t.Context()

	// An operator retry still links to the already audited first failure.
	queueRevocationSchedule(t, activity, def, "failed")

	failed := claimPlugin(t, store)
	if _, err := store.Finish(ctx, failed, repository.PluginResult{State: plugins.RunFailed, Message: "plugin.execution_failed"}); err != nil {
		t.Fatal(err)
	}

	_, sending := revocationPair(t, store, activity, def)

	if err := store.Retry(ctx, failed.PluginID, failed.ID, failed.Revision); err != nil {
		t.Fatal(err)
	}

	retired := database.User{Username: "retired", RoleID: database.AdminRole}
	missing := database.User{Username: "missing", RoleID: database.AdminRole}

	const perActor = 8

	for _, actor := range []*database.User{&retired, &missing} {
		if err := db.ORM().Create(actor).Error; err != nil {
			t.Fatal(err)
		}

		def.RunAsUserID = actor.ID

		for i := range perActor {
			queueRevocationSchedule(t, activity, def, fmt.Sprintf("%s-%d", actor.Username, i))
		}
	}

	if err := db.ORM().Delete(&retired).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Unscoped().Delete(&missing).Error; err != nil {
		t.Fatal(err)
	}

	item, err := store.Get(ctx, def.PluginID)
	if err != nil {
		t.Fatal(err)
	}

	var statements int

	count := func(tx *gorm.DB) {
		switch tx.Statement.Table {
		case "users", "schedule_runs", "audit_events":
			statements++
		}
	}
	if err := db.ORM().Callback().Query().After("gorm:query").Register("test:revocation-reads", count); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Callback().Update().After("gorm:update").Register("test:revocation-updates", count); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Callback().Create().After("gorm:create").Register("test:revocation-audits", count); err != nil {
		t.Fatal(err)
	}

	savePlugin(t, store, item, plugins.Disabled)

	if statements > 8 {
		t.Fatal("revocation issued per-execution writes or lookups", statements)
	}

	var outbox []database.PluginRun
	if err := db.ORM().Find(&outbox).Error; err != nil || len(outbox) != 2*perActor+3 {
		t.Fatal("unexpected plugin work after revocation", len(outbox), err)
	}

	for _, row := range outbox {
		if row.Lease != "" || row.NextAttemptAt != 0 {
			t.Fatal("revoked work still leased or due", row.ID)
		}

		if row.ID == sending.ID {
			if row.State != plugins.RunFailed || row.Error != plugins.RequestFailed || len(row.Payload) != 0 {
				t.Fatal("revoked send did not fail permanently", row.State, row.Error)
			}
		} else if row.State != plugins.RunCancelled || row.Error != "" || len(row.Payload) != 0 {
			t.Fatal("cancelled work retained payload or retry diagnostic", row.ID, row.State, row.Error)
		}
	}

	var runs []database.ScheduleRun
	if err := db.ORM().Find(&runs).Error; err != nil || len(runs) != len(outbox) {
		t.Fatal("lost linked executions", len(runs), err)
	}

	for _, run := range runs {
		state, message := execution.Cancelled, "plugin.schedule_cancelled"

		switch run.ScheduleID {
		case "failed":
			state, message = execution.Failed, "plugin.execution_failed"
		case "sending":
			state, message = execution.Failed, plugins.RequestFailed
		}

		if run.State != state || run.Message != message || run.FinishedAt == 0 {
			t.Fatal("incorrect first terminal result", run)
		}
	}

	if _, err := store.Finish(ctx, sending, repository.PluginResult{State: plugins.RunDelivered}); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("revoked lease changed the outcome", err)
	}

	var rows []database.AuditEvent
	if err := db.ORM().Find(&rows).Error; err != nil || len(rows) != len(runs) {
		t.Fatal("expected one audit per execution", len(rows), err)
	}

	outcomes := make(map[audit.Outcome]int)
	actors := make(map[string]int)

	for _, row := range rows {
		if row.Action != "server.plugin" || row.Target != "server:first" || row.CreatedAt == 0 {
			t.Fatal("wrong audit event", row)
		}

		if row.Username == retired.Username && (row.UserID == nil || *row.UserID != retired.ID) || row.Username == missing.Username && row.UserID != nil {
			t.Fatal("wrong retained actor", row)
		}

		actors[row.Username]++
		outcomes[row.Outcome]++
	}

	if actors[retired.Username] != perActor || actors[missing.Username] != perActor || outcomes[audit.Cancelled] != 2*perActor+1 || outcomes[audit.Failed] != 2 {
		t.Fatal("incorrect terminal audits", actors, outcomes)
	}
}

func TestPluginRevocationAuditRollback(t *testing.T) {
	db, store, activity, def := actionSchedule(t)
	ctx := t.Context()
	pending, sending := revocationPair(t, store, activity, def)

	item, err := store.Get(ctx, def.PluginID)
	if err != nil {
		t.Fatal(err)
	}

	failure := errors.New("audit unavailable")

	if err := db.ORM().Callback().Create().After("gorm:create").Register("test:reject-revocation", func(tx *gorm.DB) {
		if tx.Statement.Table == "audit_events" {
			_ = tx.AddError(failure)
		}
	}); err != nil {
		t.Fatal(err)
	}

	previous := item.Generation

	item.Generation, item.State = previous+"+", plugins.Disabled
	if lease, err := store.Save(ctx, &item, previous); !errors.Is(err, failure) || lease != "" {
		t.Fatal("failed revocation leaked an interruption", lease, err)
	}

	if saved, err := store.Get(ctx, def.PluginID); err != nil || saved.State != plugins.Enabled || saved.Generation != previous {
		t.Fatal("installation changed despite rollback", saved, err)
	}

	for _, id := range []string{"backoff", "sending"} {
		if saved, err := activity.Schedule(ctx, id); err != nil || !saved.Enabled || saved.Revision != def.Revision {
			t.Fatal("schedule paused despite rollback", saved, err)
		}
	}

	var outbox []database.PluginRun
	if err := db.ORM().Order("id").Find(&outbox).Error; err != nil || len(outbox) != 2 {
		t.Fatal("missing outbox work", len(outbox), err)
	}

	if outbox[0].ID != pending.ID || outbox[0].State != plugins.RunPending || outbox[0].Error != "plugin.temporary_failure" || outbox[0].NextAttemptAt == 0 || len(outbox[0].Payload) == 0 {
		t.Fatal("lost pending retry on rollback")
	}

	if outbox[1].ID != sending.ID || outbox[1].State != plugins.RunSending || outbox[1].Lease != sending.Lease {
		t.Fatal("lost in-flight lease on rollback")
	}

	for _, row := range outbox {
		if run, err := activity.Run(ctx, row.ScheduleRunID); err != nil || run.State != execution.Running || run.FinishedAt != 0 {
			t.Fatal("execution closed despite rollback", run, err)
		}
	}

	var audits int64
	if err := db.ORM().Model(&database.AuditEvent{}).Count(&audits).Error; err != nil || audits != 0 {
		t.Fatal("audit escaped rollback", audits, err)
	}
}
