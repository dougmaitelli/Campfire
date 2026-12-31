package repository_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/limits"
)

func historyStore(t *testing.T) (*database.Database, *repository.ActivityRepository) {
	t.Helper()

	db, err := database.Open(context.Background(), testDatabaseSource(t))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	return db, repository.NewActivityRepository(db.ORM())
}

func TestAuditRecoveryPreservesOriginalAction(t *testing.T) {
	db, store := historyStore(t)
	ctx := t.Context()

	pending := database.AuditEvent{ID: "request", Action: "status_page.create", Target: "status-page:my-page", Outcome: audit.Pending}
	if err := store.BeginAudit(ctx, &pending); err != nil {
		t.Fatal(err)
	}

	if err := store.Recover(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	var row database.AuditEvent
	if err := db.ORM().First(&row, "id = ?", pending.ID).Error; err != nil ||
		row.Action != pending.Action || row.Target != pending.Target || row.Outcome != audit.Interrupted {
		t.Fatal("unexpected stored request after recovery", row, err)
	}
}

func TestScheduleHistoryExcludesDirectOperationsBeforePagination(t *testing.T) {
	db, store := historyStore(t)
	ctx := t.Context()

	for i := range 252 {
		run := database.ScheduleRun{ID: fmt.Sprintf("run-%03d", i), ServerID: "game", State: "succeeded", CreatedAt: int64(i + 1), Content: "private-command"}
		if i < 102 {
			// The original definition need not exist for its history to remain visible.
			run.ScheduleID = "deleted-schedule"
			run.Recurring = i%2 == 0

			if i == 101 {
				run.RetryOf = "run-100"
			}
		}

		if err := store.CreateRun(ctx, &run); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.CreateRun(ctx, &database.ScheduleRun{ID: "other-server", ScheduleID: "other-schedule", ServerID: "other", CreatedAt: 300}); err != nil {
		t.Fatal(err)
	}

	access := repository.ScheduleAccess{AllServers: true, IncludePlugins: true}
	firstPage := pagination.Request{Page: 1, Size: 100}
	secondPage := pagination.Request{Page: 2, Size: 100}

	first, err := store.ExecutionPage(ctx, access, "game", "", firstPage)
	if err != nil || first.Pagination.TotalItems != 102 || len(first.Items) != 100 || first.Items[0].ID != "run-101" || first.Items[0].RetryOf != "run-100" {
		t.Fatal("schedule pagination lost scheduled attempts", len(first.Items), err)
	}

	for _, run := range first.Items {
		if run.ScheduleID == "" || run.Content != "" || run.ServerID != "game" {
			t.Fatal("schedule history leaked a direct operation, command, or server", run)
		}
	}

	second, err := store.ExecutionPage(ctx, access, "game", "", secondPage)
	if err != nil || len(second.Items) != 2 || second.Items[0].ID != "run-001" || second.Items[1].ID != "run-000" {
		t.Fatal("schedule history skipped attempts", second, err)
	}

	visible, err := store.ExecutionPage(ctx, repository.ScheduleAccess{}, "", "", firstPage)
	if err != nil || visible.Pagination.TotalItems != 0 || len(visible.Items) != 0 {
		t.Fatal("schedule history bypassed server visibility", visible, err)
	}

	activity := repository.NewServerActivityRepository(db.ORM())

	operations, err := activity.List(ctx, "game", repository.ServerActivityAccess{ManualOperations: true}, repository.ServerActivityFilter{Kind: "operations"}, firstPage)
	if err != nil || operations.Pagination.TotalItems != 150 || len(operations.Items) != 100 || operations.Items[0].Key != "operation:run-251" {
		t.Fatal("direct operation history was removed", len(operations.Items), err)
	}

	for i := range 110 {
		if err := store.CreateRun(ctx, &database.ScheduleRun{ID: fmt.Sprintf("other-%03d", i), ScheduleID: "other-schedule", ServerID: "game", CreatedAt: int64(1000 + i)}); err != nil {
			t.Fatal(err)
		}
	}

	filtered, err := store.ExecutionPage(ctx, access, "game", "deleted-schedule", firstPage)
	if err != nil || filtered.Pagination.TotalItems != 102 || len(filtered.Items) != 100 || filtered.Items[0].ID != "run-101" {
		t.Fatal("schedule filter was applied after pagination", filtered, err)
	}

	filtered, err = store.ExecutionPage(ctx, access, "game", "deleted-schedule", secondPage)
	if err != nil || len(filtered.Items) != 2 || filtered.Items[0].ID != "run-001" {
		t.Fatal("filtered history skipped attempts", filtered, err)
	}

	filtered, err = store.ExecutionPage(ctx, repository.ScheduleAccess{}, "", "deleted-schedule", firstPage)
	if err != nil || filtered.Pagination.TotalItems != 0 || len(filtered.Items) != 0 {
		t.Fatal("schedule filter bypassed visibility", filtered, err)
	}
}

func TestHistoryPruningPreservesActiveAndRecentlyFinishedRecords(t *testing.T) {
	db, store := historyStore(t)
	ctx := context.Background()
	cutoff := time.Now().UTC().Truncate(time.Second).Add(-30 * limits.Day)

	old := cutoff.Add(-time.Hour).Unix()
	for _, state := range []execution.State{"succeeded", "failed", "interrupted", "cancelled", "skipped", "queued", "dispatching", "running", "unknown"} {
		if err := store.CreateRun(ctx, &database.ScheduleRun{ID: string(state), ScheduleID: "deleted", State: state, CreatedAt: old, FinishedAt: old}); err != nil {
			t.Fatal(err)
		}
	}

	for _, item := range []database.ScheduleRun{
		{ID: "recent-finish", ScheduleID: "deleted", State: "succeeded", CreatedAt: old, FinishedAt: cutoff.Add(time.Hour).Unix()},
		{ID: "at-cutoff", ScheduleID: "deleted", State: "failed", CreatedAt: old, FinishedAt: cutoff.Unix()},
		{ID: "no-finish", ScheduleID: "deleted", State: "succeeded", CreatedAt: old},
	} {
		if err := store.CreateRun(ctx, &item); err != nil {
			t.Fatal(err)
		}
	}

	for _, outcome := range []audit.Outcome{"succeeded", "failed", "accepted", "interrupted", "cancelled", "skipped", "pending", "unknown"} {
		if err := store.BeginAudit(ctx, &database.AuditEvent{ID: string(outcome), Outcome: outcome, CreatedAt: old}); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.BeginAudit(ctx, &database.AuditEvent{ID: "at-cutoff", Outcome: "succeeded", CreatedAt: cutoff.Unix()}); err != nil {
		t.Fatal(err)
	}

	if more, err := store.PruneHistory(ctx, repository.HistoryCutoffs{}); err != nil || more {
		t.Fatal("disabled retention failed", err)
	}

	var count int64
	if err := db.ORM().Model(&database.ScheduleRun{}).Count(&count).Error; err != nil || count != 12 {
		t.Fatal("disabled retention changed records", count, err)
	}

	if more, err := store.PruneHistory(ctx, repository.HistoryCutoffs{Operations: cutoff}); err != nil || more {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.AuditEvent{}).Count(&count).Error; err != nil || count != 9 {
		t.Fatal("operation policy changed audit history", count, err)
	}

	runs, err := store.ExecutionPage(ctx, repository.ScheduleAccess{AllServers: true}, "", "", pagination.Request{Page: 1, Size: pagination.DefaultSize})
	if err != nil || len(runs.Items) != 7 {
		t.Fatal("terminal pruning failed", len(runs.Items), err)
	}

	for _, run := range runs.Items {
		if run.ID == "succeeded" || run.ID == "failed" || run.ID == "interrupted" || run.ID == "cancelled" || run.ID == "skipped" {
			t.Fatal("expired result retained", run.ID)
		}
	}

	if more, err := store.PruneHistory(ctx, repository.HistoryCutoffs{Audit: cutoff}); err != nil || more {
		t.Fatal(err)
	}

	audit, err := store.AuditPage(ctx, "", "", pagination.Request{Page: 1, Size: pagination.DefaultSize})
	if err != nil || len(audit.Items) != 3 {
		t.Fatal("audit pruning failed", len(audit.Items), err)
	}

	if err := db.ORM().Model(&database.ScheduleRun{}).Count(&count).Error; err != nil || count != 7 {
		t.Fatal("audit policy changed operations", count, err)
	}
	// A request that was pending during cleanup can still record its outcome.
	if err := store.FinishAudit(ctx, database.AuditEvent{ID: "pending", Outcome: "succeeded"}); err != nil {
		t.Fatal(err)
	}

	if _, err := store.PruneHistory(ctx, repository.HistoryCutoffs{Audit: cutoff}); err != nil {
		t.Fatal(err)
	}

	audit, err = store.AuditPage(ctx, "", "", pagination.Request{Page: 1, Size: pagination.DefaultSize})
	if err != nil || len(audit.Items) != 2 {
		t.Fatal("completed request did not become eligible", len(audit.Items), err)
	}
}

func TestHistoryPruningIsBatchedAndKeepsOlderRecentFinishes(t *testing.T) {
	db, store := historyStore(t)
	ctx := context.Background()
	cutoff := time.Now().UTC().Truncate(time.Second)

	items := make([]database.AuditEvent, 1005)
	for i := range items {
		items[i] = database.AuditEvent{ID: fmt.Sprintf("audit-%04d", i), Outcome: "succeeded", CreatedAt: cutoff.Add(-time.Hour).Unix()}
	}

	if err := db.ORM().CreateInBatches(items, 100).Error; err != nil {
		t.Fatal(err)
	}

	if more, err := store.PruneHistory(ctx, repository.HistoryCutoffs{Audit: cutoff}); err != nil || !more {
		t.Fatal("backlog not reported", err)
	}

	var count int64
	if err := db.ORM().Model(&database.AuditEvent{}).Count(&count).Error; err != nil || count != 5 {
		t.Fatal("batch was not bounded", count, err)
	}

	if more, err := store.PruneHistory(ctx, repository.HistoryCutoffs{Audit: cutoff}); err != nil || more {
		t.Fatal("backlog did not finish", err)
	}

	for _, item := range []database.ScheduleRun{
		{ID: "expired", ScheduleID: "deleted", State: "succeeded", CreatedAt: cutoff.Add(-time.Hour).Unix(), FinishedAt: cutoff.Add(-time.Minute).Unix()},
		{ID: "retained", ScheduleID: "deleted", State: "succeeded", CreatedAt: cutoff.Add(-2 * time.Hour).Unix(), FinishedAt: cutoff.Add(time.Hour).Unix()},
	} {
		if err := store.CreateRun(ctx, &item); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := store.PruneHistory(ctx, repository.HistoryCutoffs{Operations: cutoff}); err != nil {
		t.Fatal(err)
	}

	runs, err := store.ExecutionPage(ctx, repository.ScheduleAccess{AllServers: true}, "", "", pagination.Request{Page: 1, Size: 1})
	if err != nil || runs.Pagination.TotalItems != 1 || len(runs.Items) != 1 || runs.Items[0].ID != "retained" {
		t.Fatal("pruning lost retained history", len(runs.Items), err)
	}
}
