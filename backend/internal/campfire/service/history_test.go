package service

import (
	"context"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/limits"
)

func TestHistoryRetentionWorkerPreservesSchedulesAndRecentRecovery(t *testing.T) {
	s, db, _, owner := activityFixture(t)
	s.Retention = HistoryRetention{AuditDays: 1, OperationDays: 1}

	schedule := savedSchedule(t, s, owner, "backup")
	if err := db.ORM().Model(&database.Schedule{}).Where("id = ?", schedule.ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	old := time.Now().Add(-2 * limits.Day).Unix()
	for _, item := range []database.ScheduleRun{
		{ID: "expired", ServerID: "game", State: "succeeded", CreatedAt: old, FinishedAt: old},
		{ID: "recover", ServerID: "game", State: "dispatching", CreatedAt: old},
	} {
		if err := s.Store.CreateRun(context.Background(), &item); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.Store.BeginAudit(context.Background(), &database.AuditEvent{ID: "expired", Outcome: "succeeded", CreatedAt: old}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(s.Close)

	deadline := time.Now().Add(3 * time.Second)

	for {
		var count int64
		if err := db.ORM().Model(&database.ScheduleRun{}).Where("id = ?", "expired").Count(&count).Error; err != nil {
			t.Fatal(err)
		}

		if count == 0 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("background retention did not run")
		}

		time.Sleep(10 * time.Millisecond)
	}

	run, err := s.Store.Run(ctx, "recover")
	if err != nil || run.State != "interrupted" || run.FinishedAt <= old {
		t.Fatal("recent recovery result was deleted", err)
	}

	if _, err := s.Store.Schedule(ctx, schedule.ID); err != nil {
		t.Fatal("retention deleted schedule definition", err)
	}

	audit, err := s.Store.AuditPage(ctx, "", "", pagination.Request{Page: 1, Size: 100})
	if err != nil {
		t.Fatal(err)
	}

	for _, item := range audit.Items {
		if item.ID == "expired" {
			t.Fatal("audit worker did not prune")
		}
	}

	cancel()
	s.Close()
}

func TestHistoryRetentionUsesIndependentInboxAge(t *testing.T) {
	s, db, _, _ := activityFixture(t)
	now := time.Now().Truncate(time.Second)
	expired := database.Notification{Title: "Old", CreatedAt: now.Add(-2 * limits.Day).Unix()}
	recent := database.Notification{Title: "Current", CreatedAt: now.Add(-12 * time.Hour).Unix()}

	for _, msg := range []*database.Notification{&expired, &recent} {
		if err := db.ORM().Create(msg).Error; err != nil {
			t.Fatal(err)
		}
	}

	s.Retention.NotificationDays = 1
	if _, err := s.pruneHistory(t.Context(), now); err != nil {
		t.Fatal(err)
	}

	var retained []database.Notification
	if err := db.ORM().Find(&retained).Error; err != nil || len(retained) != 1 || retained[0].ID != recent.ID {
		t.Fatal("wrong inbox retention", retained, err)
	}
}

func TestIdlePluginReceiptsExpireWithoutHistoryRetention(t *testing.T) {
	s, db, _, _ := activityFixture(t)
	now := time.Now().Truncate(time.Second)
	admission := now.Add(-time.Minute).Unix()
	replay := now.Unix() - 2*plugins.WebhookSkew

	manual := []database.PluginManualReceipt{
		{PluginID: "removed", UserID: 1, RunID: "expired", AcceptedAt: admission},
		{PluginID: "removed", UserID: 1, RunID: "live", AcceptedAt: admission + 1},
	}
	hooks := []database.PluginWebhookReceipt{
		{PluginID: "removed", DeliveryID: "expired", AcceptedAt: replay - 1},
		{PluginID: "removed", DeliveryID: "live", AcceptedAt: replay},
	}

	if err := db.ORM().Create(&manual).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Create(&hooks).Error; err != nil {
		t.Fatal(err)
	}

	if more, err := s.pruneHistory(t.Context(), now); err != nil || more {
		t.Fatal("idle receipt cleanup", more, err)
	}

	if err := db.ORM().Find(&manual).Error; err != nil || len(manual) != 1 || manual[0].RunID != "live" {
		t.Fatal("wrong manual admission window", manual, err)
	}

	if err := db.ORM().Find(&hooks).Error; err != nil || len(hooks) != 1 || hooks[0].DeliveryID != "live" {
		t.Fatal("wrong webhook replay window", hooks, err)
	}
}

func TestHistoryRetentionValidation(t *testing.T) {
	for _, config := range []HistoryRetention{{AuditDays: -1}, {OperationDays: -1}, {NotificationDays: -1}, {AuditDays: 36501}, {OperationDays: 36501}, {NotificationDays: 36501}} {
		if config.Validate() == nil {
			t.Fatal("invalid history age accepted", config)
		}
	}

	for _, config := range []HistoryRetention{{}, {AuditDays: 36500, OperationDays: 1}} {
		if err := config.Validate(); err != nil {
			t.Fatal(err)
		}
	}
}
