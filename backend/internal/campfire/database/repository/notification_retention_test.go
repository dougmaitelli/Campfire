package repository_test

import (
	"slices"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/notification"
	"campfire/internal/shared/limits"
)

func TestNotificationExpiryReleasesDisabledPushQueue(t *testing.T) {
	f := setupPush(t)
	db := f.db.ORM()
	store := repository.NewNotificationRepository(db)

	f.must(f.sub(1, "first", "phone", "a"))

	legacy := f.emit(notification.TargetAccount, "1")
	leased := f.emit(notification.TargetAccount, "1")
	fresh := f.emit(notification.TargetAccount, "1")
	old := f.now.Add(-2 * time.Hour).Unix()
	f.must(db.Model(&database.Notification{}).Where("id IN ?", []int64{legacy, leased}).Update("created_at", old).Error)
	f.must(db.Model(&database.PushJob{}).Where("notification_id = ?", leased).Updates(map[string]any{"lease": "active", "next_attempt_at": f.now.Add(time.Minute).Unix()}).Error)

	check := func(now time.Time, want ...int64) {
		t.Helper()

		_, err := store.ExpireDeliveries(t.Context(), now)
		f.must(err)

		var ids []int64
		f.must(db.Model(&database.PushJob{}).Order("notification_id").Pluck("notification_id", &ids).Error)

		if !slices.Equal(ids, want) {
			t.Fatal("wrong push jobs after expiry", ids, want)
		}
	}

	check(f.now, leased, fresh)
	check(f.now.Add(time.Minute), fresh)
	check(f.now.Add(2 * time.Hour))
}

func TestNotificationRetentionProtectsPendingDeliveries(t *testing.T) {
	f := setupPush(t)
	ctx := t.Context()
	db := f.db.ORM()
	store := repository.NewActivityRepository(db)
	cutoff := f.now.Add(-limits.DefaultNotificationRetentionDays * limits.Day)
	before := repository.HistoryCutoffs{Notifications: cutoff}
	old := cutoff.Add(-time.Hour).Unix()
	pending := f.emit(notification.TargetAccount, "1")
	failed := f.emit(notification.TargetAccount, "1")
	atCutoff := f.emit(notification.TargetAccount, "1")
	f.must(db.Model(&database.Notification{}).Where("id = ?", atCutoff).Update("created_at", cutoff.Unix()).Error)
	f.must(db.Create(&database.NotificationDelivery{NotificationID: pending, State: notification.DeliveryPending}).Error)
	f.must(db.Create(&database.NotificationDelivery{NotificationID: failed, State: notification.DeliveryFailed}).Error)
	f.must(f.sub(1, "first", "phone", "key"))

	live := f.emit(notification.TargetAccount, "1")
	leased := f.emit(notification.TargetAccount, "1")
	expired := f.emit(notification.TargetAccount, "1")
	f.must(db.Model(&database.PushJob{}).Where("notification_id IN ?", []int64{leased, expired}).Update("expires_at", old).Error)
	f.must(db.Model(&database.PushJob{}).Where("notification_id = ?", leased).Updates(map[string]any{"lease": "active", "next_attempt_at": f.now.Add(time.Hour).Unix()}).Error)
	f.must(db.Model(&database.Notification{}).Where("id <> ?", atCutoff).Update("created_at", old).Error)

	check := func(want ...int64) {
		t.Helper()

		var ids []int64
		f.must(db.Model(&database.Notification{}).Order("id").Pluck("id", &ids).Error)

		if !slices.Equal(ids, want) {
			t.Fatalf("retained notifications %v, want %v", ids, want)
		}

		var receipts []int64
		f.must(db.Model(&database.NotificationRecipient{}).Order("notification_id").Pluck("notification_id", &receipts).Error)

		if !slices.Equal(receipts, want) {
			t.Fatalf("retained recipients %v, want %v", receipts, want)
		}
	}

	_, err := store.PruneHistory(ctx, repository.HistoryCutoffs{Operations: cutoff})
	f.must(err)
	check(pending, failed, atCutoff, live, leased, expired)

	_, err = store.PruneHistory(ctx, before)
	f.must(err)
	check(pending, atCutoff, live, leased)
	f.must(db.Model(&database.NotificationDelivery{}).Where("notification_id = ?", pending).Update("state", notification.DeliveryDelivered).Error)
	f.must(db.Model(&database.PushJob{}).Where("notification_id IN ?", []int64{live, leased}).Updates(map[string]any{"lease": "", "expires_at": old}).Error)

	_, err = store.PruneHistory(ctx, before)
	f.must(err)
	check(atCutoff)

	for _, row := range []any{&database.PushJob{}, &database.NotificationDelivery{}} {
		var count int64
		f.must(db.Model(row).Count(&count).Error)

		if count != 0 {
			t.Fatalf("%d orphaned %T records", count, row)
		}
	}
}

func TestNotificationRetentionBatchesAndProtectsPluginQuota(t *testing.T) {
	db, store := historyStore(t)
	now := time.Now()
	items := make([]database.Notification, 1001)

	for i := range items {
		items[i] = database.Notification{Kind: notification.KindAlert, CreatedAt: now.Add(-time.Hour).Unix()}
	}

	if err := db.ORM().CreateInBatches(items, 100).Error; err != nil {
		t.Fatal(err)
	}

	recent := database.Notification{Kind: notification.KindPlugin, PluginID: "example.news", CreatedAt: now.Add(-2 * time.Minute).Unix()}
	if err := db.ORM().Create(&recent).Error; err != nil {
		t.Fatal(err)
	}

	before := repository.HistoryCutoffs{Notifications: now}
	if more, err := store.PruneHistory(t.Context(), before); err != nil || !more {
		t.Fatal("expected another batch", more, err)
	}

	var count int64
	if err := db.ORM().Model(&database.Notification{}).Count(&count).Error; err != nil || count != 2 {
		t.Fatal("unbounded cleanup", count, err)
	}

	if more, err := store.PruneHistory(t.Context(), before); err != nil || more {
		t.Fatal("cleanup did not finish", more, err)
	}

	var remaining []database.Notification
	if err := db.ORM().Find(&remaining).Error; err != nil || len(remaining) != 1 || remaining[0].ID != recent.ID {
		t.Fatal("cleanup changed the active plugin quota", remaining, err)
	}
}
