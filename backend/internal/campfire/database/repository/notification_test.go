package repository_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
)

func TestNotificationReadWatermarksAndDeliveryExhaustion(t *testing.T) {
	db, _ := historyStore(t)
	if err := db.ORM().Create(&database.User{ID: 1, Username: "admin", RoleID: database.AdminRole, CredentialVersion: 1}).Error; err != nil {
		t.Fatal(err)
	}

	store := repository.NewNotificationRepository(db.ORM())
	access := repository.NotificationAccess{UserID: 1, Admin: true, ServerView: true, SparkView: true}
	ctx := t.Context()

	first := database.Notification{TargetType: "account", TargetID: "1", Title: "First", CreatedAt: time.Now().Unix()}
	if err := store.Emit(ctx, &first, true); err != nil {
		t.Fatal(err)
	}

	second := database.Notification{TargetType: "account", TargetID: "1", Title: "Second", CreatedAt: time.Now().Unix()}
	if err := store.Emit(ctx, &second, false); err != nil {
		t.Fatal(err)
	}

	if err := store.MarkAllRead(ctx, access, first.ID, time.Now()); err != nil {
		t.Fatal(err)
	}

	count, err := store.Unread(ctx, access)
	if err != nil || count != 1 {
		t.Fatal("read-all acknowledged a newer message", count, err)
	}

	older, err := store.Page(ctx, access, false, pagination.Request{Page: 2, Size: 1})
	if err != nil || older.Pagination.TotalItems != 2 || len(older.Items) != 1 || older.Items[0].ID != first.ID || older.Items[0].ReadAt == 0 {
		t.Fatal("missing older read notification", older, err)
	}

	page, err := store.Page(ctx, access, true, pagination.Request{Page: 1, Size: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != second.ID || page.Pagination.TotalItems != 1 || page.Pagination.TotalPages != 1 {
		t.Fatal("numbered inbox ignored unread/access filters", page, err)
	}

	now := time.Now()
	for attempt := range notification.DeliveryAttempts {
		due, err := store.DueDeliveries(ctx, now)
		if err != nil || len(due) != 1 {
			t.Fatal("queued delivery missing", attempt, err)
		}

		out := notification.Outcome{State: notification.DeliveryPending, Error: "Apprise request failed", At: now, Next: now.Add(time.Minute)}
		if attempt == notification.DeliveryAttempts-1 {
			out.State, out.Next = notification.DeliveryFailed, time.Time{}
		}

		if err := store.FinishDelivery(ctx, due[0], out); err != nil {
			t.Fatal(err)
		}

		now = now.Add(time.Minute)
	}

	pending, failed, err := store.DeliveryCounts(ctx)
	if err != nil || pending != 0 || failed != 1 {
		t.Fatal("unbounded external retries", pending, failed, err)
	}

	if err := store.RetryDeliveries(ctx, now); err != nil {
		t.Fatal(err)
	}

	due, err := store.DueDeliveries(ctx, now)
	if err != nil || len(due) != 1 || due[0].Attempts != 0 {
		t.Fatal("manual retry did not reset exhausted delivery", err)
	}

	if err := db.ORM().Create(&database.User{ID: 2, Username: "other-admin", PasswordHash: "encoded", RoleID: database.AdminRole, CredentialVersion: 1}).Error; err != nil {
		t.Fatal(err)
	}

	if err := repository.NewAccessRepository(db.ORM()).DeleteUser(ctx, 1); err != nil {
		t.Fatal(err)
	}

	var receipts int64
	if err := db.ORM().Model(&database.NotificationRecipient{}).Count(&receipts).Error; err != nil || receipts != 0 {
		t.Fatal("user deletion left read receipts", receipts, err)
	}

	if err := db.ORM().Delete(&database.Notification{}, first.ID).Error; err != nil {
		t.Fatal(err)
	}

	var deliveries int64
	if err := db.ORM().Model(&database.NotificationDelivery{}).Count(&deliveries).Error; err != nil || deliveries != 0 {
		t.Fatal("message deletion left delivery data", deliveries, err)
	}
}

func TestNotificationExpiryAllowsSettlementWithoutAnotherSend(t *testing.T) {
	db, _ := historyStore(t)
	store := repository.NewNotificationRepository(db.ORM())
	ctx := t.Context()
	deadline := time.Now().Truncate(time.Second)
	before := deadline.Add(-time.Second)

	for range 2 {
		item := database.Notification{TargetType: notification.TargetServer, TargetID: "first", CreatedAt: deadline.Add(-notification.DeliveryTTL).Unix()}
		if err := store.Emit(ctx, &item, true); err != nil {
			t.Fatal(err)
		}
	}

	batch, err := store.DueDeliveries(ctx, before)
	if err != nil || len(batch) != 2 {
		t.Fatal(batch, err)
	}

	if _, err := store.ExpireDeliveries(ctx, deadline); err != nil {
		t.Fatal(err)
	}

	if due, err := store.DueDeliveries(ctx, deadline); err != nil || len(due) != 0 {
		t.Fatal("settlement window reopened expired work", due, err)
	}

	// The first request succeeded before expiry; the other never left the batch.
	if err := store.FinishDelivery(ctx, batch[0], notification.Outcome{At: before, State: notification.DeliveryDelivered}); err != nil {
		t.Fatal(err)
	}

	if err := store.FinishDelivery(ctx, batch[1], notification.Outcome{At: deadline, State: notification.DeliveryFailed, Error: notification.ExpiredMessage, Skipped: true}); err != nil {
		t.Fatal(err)
	}

	var rows []database.NotificationDelivery
	if err := db.ORM().Order("notification_id").Find(&rows).Error; err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}

	if rows[0].State != notification.DeliveryDelivered || rows[0].Attempts != 1 || rows[0].DeliveredAt != before.Unix() {
		t.Fatal("expiry displaced an accepted response", rows[0])
	}

	if rows[1].State != notification.DeliveryFailed || rows[1].Attempts != 0 || rows[1].Error != notification.ExpiredMessage {
		t.Fatal("unsent batch item counted as a send", rows[1])
	}
}

func TestNotificationRetriesRespectOriginalExpiry(t *testing.T) {
	db, _ := historyStore(t)
	store := repository.NewNotificationRepository(db.ORM())
	ctx := t.Context()
	now := time.Now().Truncate(time.Second)

	item := database.Notification{TargetType: notification.TargetServer, TargetID: "first", CreatedAt: now.Add(-time.Hour).Unix()}
	if err := store.Emit(ctx, &item, true); err != nil {
		t.Fatal(err)
	}

	before := now.Add(-time.Second)

	due, err := store.DueDeliveries(ctx, before)
	if err != nil || len(due) != 1 {
		t.Fatal("missing live delivery", due, err)
	}

	if err := store.FinishDelivery(ctx, due[0], notification.Outcome{At: before, State: notification.DeliveryFailed}); err != nil {
		t.Fatal(err)
	}

	if err := store.RetryServerDelivery(ctx, "first", item.ID, before); err != nil {
		t.Fatal(err)
	}

	if due, err := store.DueDeliveries(ctx, now); err != nil || len(due) != 0 {
		t.Fatal("manual retry extended delivery lifetime", due, err)
	}

	if _, err := store.ExpireDeliveries(ctx, now.Add(notification.SettlementTimeout)); err != nil {
		t.Fatal(err)
	}

	if err := store.RetryServerDelivery(ctx, "first", item.ID, now); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatal("accepted expired server retry", err)
	}

	if err := store.RetryDeliveries(ctx, now); err != nil {
		t.Fatal(err)
	}

	var row database.NotificationDelivery
	if err := db.ORM().Take(&row, "notification_id = ?", item.ID).Error; err != nil || row.State != notification.DeliveryFailed || row.NextAttemptAt != 0 || row.Attempts != 0 {
		t.Fatal("bulk retry revived expired delivery", row, err)
	}

	activity := repository.NewServerActivityRepository(db.ORM())
	access := repository.ServerActivityAccess{ManageNotifications: true}

	details, err := activity.Details(ctx, "first", fmt.Sprintf("notification:%d", item.ID), access)
	if err != nil || details.Notification == nil || details.Notification.CanRetry || details.Notification.Error != notification.ExpiredMessage {
		t.Fatal("wrong activity retry status", details.Notification, err)
	}
}

func TestScopedAndBulkRetriesRequeueOnlyFailedDeliveries(t *testing.T) {
	db, _ := historyStore(t)
	store := repository.NewNotificationRepository(db.ORM())
	ctx := t.Context()
	now := time.Unix(1000, 0)
	seed := func(serverID string) int64 {
		t.Helper()

		item := database.Notification{TargetType: notification.TargetServer, TargetID: serverID, Kind: notification.KindAlert, Severity: notification.SeverityFailure, Title: "Alert", CreatedAt: now.Unix()}
		if err := db.ORM().Create(&item).Error; err != nil {
			t.Fatal(err)
		}

		delivery := database.NotificationDelivery{NotificationID: item.ID, State: notification.DeliveryFailed, Attempts: 8, Error: "Delivery failed", DeliveredAt: 100}
		if err := db.ORM().Omit("Notification").Create(&delivery).Error; err != nil {
			t.Fatal(err)
		}

		return item.ID
	}
	first := seed("first")
	second := seed("second")
	otherOnFirst := seed("first")

	if err := store.RetryServerDelivery(ctx, "first", second, now); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatalf("retry on wrong server: %v", err)
	}

	if err := store.RetryServerDelivery(ctx, "first", first, now); err != nil {
		t.Fatal(err)
	}

	if err := store.RetryServerDelivery(ctx, "first", first, now); !errors.Is(err, repository.ErrAccessConflict) {
		t.Fatalf("retry on pending delivery: %v", err)
	}

	// A second failure on the same server still belongs to bulk retry.
	later := now.Add(time.Minute)
	if err := store.RetryDeliveries(ctx, later); err != nil {
		t.Fatal(err)
	}

	for id, due := range map[int64]time.Time{first: now, second: later, otherOnFirst: later} {
		var delivery database.NotificationDelivery
		if err := db.ORM().Take(&delivery, "notification_id = ?", id).Error; err != nil {
			t.Fatal(err)
		}

		if delivery.State != notification.DeliveryPending || delivery.NextAttemptAt != due.Unix() || delivery.Attempts != 0 || delivery.DeliveredAt != 0 || delivery.Error != "" {
			t.Fatalf("delivery %d not reset at %v: %+v", id, due, delivery)
		}
	}
}
