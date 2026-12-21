package repository_test

import (
	"errors"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/webpush"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

type pushFixture struct {
	t   *testing.T
	db  *database.Database
	r   *repository.PushRepository
	now time.Time
}

func setupPush(t *testing.T) *pushFixture {
	t.Helper()
	db, _ := historyStore(t)

	f := &pushFixture{t: t, db: db, r: repository.NewPushRepository(db.ORM()), now: time.Now()}
	for _, row := range []any{
		&database.User{ID: 1, Username: "one", RoleID: database.AdminRole},
		&database.User{ID: 2, Username: "two", RoleID: database.UserRole},
	} {
		f.must(db.ORM().Create(row).Error)
	}

	for hash, user := range map[string]int64{"first": 1, "second": 1, "other": 2} {
		f.must(db.ORM().Create(&database.UserSession{Hash: hash, UserID: user, LastSeenAt: f.now.Unix(), ExpiresAt: f.now.Add(2 * limits.Day).Unix()}).Error)
	}

	return f
}

func (f *pushFixture) must(err error) {
	f.t.Helper()

	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *pushFixture) sub(user int64, hash, endpoint, key string) error {
	return f.r.Upsert(f.t.Context(), user, hash, webpush.Subscription{Endpoint: endpoint, Keys: webpush.Keys{P256dh: key, Auth: "secret"}})
}

func (f *pushFixture) emit(target notification.Target, id string) int64 {
	f.t.Helper()
	n := database.Notification{TargetType: target, TargetID: id, CreatedAt: f.now.Unix(), Title: "inbox"}
	f.must(repository.NewNotificationRepository(f.db.ORM()).Emit(f.t.Context(), &n, false))

	return n.ID
}

func (f *pushFixture) claim(now time.Time, want int64) *repository.PushDelivery {
	f.t.Helper()
	d, err := f.r.Claim(f.t.Context(), now)
	f.must(err)

	if want == 0 && d != nil || want != 0 && (d == nil || d.NotificationID != want) {
		f.t.Fatalf("unexpected delivery for notification %d", want)
	}

	return d
}

func TestPushRegistrationAndDeviceLifecycle(t *testing.T) {
	f := setupPush(t)
	ctx := t.Context()
	now := f.now.Add(time.Second)
	f.emit("account", "1") // no backfill
	f.must(f.sub(1, "first", "phone", "a"))
	f.must(f.sub(1, "first", "laptop", "b"))
	f.must(f.sub(2, "other", "tablet", "c"))

	if !errors.Is(f.sub(1, "other", "tablet", "c"), repository.ErrPushSession) || !errors.Is(f.sub(1, "first", "tablet", "c"), repository.ErrPushEndpointConflict) {
		t.Fatal("session mismatch or endpoint theft accepted")
	}

	id := f.emit("account", "1")
	f.must(f.sub(1, "first", "phone", "a"))        // idempotent even while queued
	f.must(f.r.Disable(ctx, 1, "second", "phone")) // wrong session cannot remove
	f.must(f.r.Disable(ctx, 1, "first", "laptop"))

	d := f.claim(now, id)
	if d.Subscription.Endpoint != "phone" {
		t.Fatal("wrong installation")
	}

	f.must(f.sub(1, "second", "phone", "rotated"))
	f.must(f.r.Finish(ctx, d, time.Time{}, true)) // late 410 from superseded keys
	f.claim(now, 0)
	id = f.emit("account", "1")

	d = f.claim(now, id)
	if d.Subscription.Keys.P256dh != "rotated" {
		t.Fatal("obsolete keys")
	}

	f.must(repository.NewAuthRepository(f.db.ORM()).Revoke(ctx, "second"))
	f.claim(now.Add(2*time.Minute), 0)
	id = f.emit("account", "2")
	f.claim(now, id)
}

func TestPushRetryAndLeaseOwnership(t *testing.T) {
	f := setupPush(t)
	ctx := t.Context()
	now := f.now.Add(time.Second)
	f.must(f.sub(1, "first", "phone", "a"))
	id := f.emit("account", "1")
	old := f.claim(now, id)
	f.claim(now, 0)
	now = now.Add(2 * time.Minute)
	current := f.claim(now, id)
	f.must(f.r.Finish(ctx, old, time.Time{}, true))

	for attempt := 2; attempt <= notification.DeliveryAttempts; attempt++ {
		if current.Attempts != attempt {
			t.Fatal("wrong attempt", current.Attempts)
		}

		next := now.Add(time.Minute)
		f.must(f.r.Finish(ctx, current, next, false))
		f.claim(now, 0)

		now = next
		if attempt < notification.DeliveryAttempts {
			current = f.claim(now, id)
		}
	}

	f.claim(now, 0)
	id = f.emit("account", "1")
	current = f.claim(now, id)
	f.emit("account", "1")
	f.must(f.r.Finish(ctx, current, time.Time{}, true))
	f.claim(now, 0)
}

func TestPushLatePublicationKeepsOnlyInbox(t *testing.T) {
	f := setupPush(t)
	f.must(f.sub(1, "first", "phone", "a"))
	f.now = f.now.Add(-notification.DeliveryTTL)
	id := f.emit("account", "1")
	db := f.db.ORM()
	f.must(db.Where("notification_id = ? AND user_id = ?", id, 1).Take(&database.NotificationRecipient{}).Error)

	var jobs int64
	f.must(db.Model(&database.PushJob{}).Count(&jobs).Error)

	if jobs != 0 {
		t.Fatal("queued push for an already expired notification")
	}
}

func TestPushAbandonedLeasesConsumeAttempts(t *testing.T) {
	f := setupPush(t)
	f.must(f.sub(1, "first", "phone", "a"))
	id := f.emit("account", "1")
	now := f.now

	for range notification.DeliveryAttempts {
		f.claim(now, id)
		now = now.Add(2 * time.Minute)
	}

	f.claim(now, 0)
}

func TestPushDeadlineBoundsLeaseRecovery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored time.Duration
		want   time.Duration
	}{
		{"legacy lifetime", limits.Day, notification.DeliveryTTL},
		{"earlier expiry", 5 * time.Minute, 5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupPush(t)
			f.must(f.sub(1, "first", "phone", "a"))
			f.now = f.now.Add(-time.Minute).Truncate(time.Second)
			id := f.emit("account", "1")
			db := f.db.ORM()

			var job database.PushJob
			f.must(db.Where("notification_id = ?", id).Take(&job).Error)

			if job.ExpiresAt != f.now.Add(notification.DeliveryTTL).Unix() {
				t.Fatal("queue lifetime did not start at notification creation")
			}

			f.must(db.Model(&job).Update("expires_at", f.now.Add(tc.stored).Unix()).Error)
			expires := f.now.Add(tc.want)

			d := f.claim(expires.Add(-time.Second), id)
			if !d.ExpiresAt.Equal(expires) {
				t.Fatalf("provider deadline %v, want %v", d.ExpiresAt, expires)
			}

			// The last worker crashed; the lease must not outlive the message.
			f.claim(expires, 0)

			var jobs int64
			f.must(db.Model(&database.PushJob{}).Count(&jobs).Error)

			if jobs != 0 {
				t.Fatal("expired lease still queued")
			}
		})
	}
}

func TestPushRechecksRecipientAndAccount(t *testing.T) {
	for _, reason := range []string{"demoted", "receipt removed", "disabled", "changed credentials"} {
		t.Run(reason, func(t *testing.T) {
			f := setupPush(t)
			f.must(f.sub(1, "first", "phone", "a"))
			id := f.emit("spark", "node")
			db := f.db.ORM()
			user := db.Model(&database.User{}).Where("id = ?", 1)

			switch reason {
			case "demoted":
				f.must(user.Update("role_id", database.UserRole).Error)
			case "receipt removed":
				f.must(db.Where("notification_id = ? AND user_id = ?", id, 1).Delete(&database.NotificationRecipient{}).Error)
			case "disabled":
				f.must(user.Update("disabled", true).Error)
			case "changed credentials":
				f.must(user.Update("credential_version", 1).Error)
			}

			f.claim(f.now.Add(time.Second), 0)

			var jobs int64
			f.must(db.Model(&database.PushJob{}).Count(&jobs).Error)

			if jobs != 0 {
				t.Fatal("inaccessible job retained")
			}
		})
	}
}

func TestPushMigrationDoesNotBackfill(t *testing.T) {
	source := testDatabaseSource(t)

	db, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}

	n := database.Notification{Title: "old", TargetType: "account", TargetID: "1"}
	if err := db.ORM().Create(&n).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Migrator().DropTable(&database.PushJob{}, &database.PushSubscription{}); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 20").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		reopened, err := database.Open(t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}

		var count int64
		if err := reopened.ORM().Model(&database.PushJob{}).Count(&count).Error; err != nil || count != 0 {
			t.Fatal(count, err)
		}

		if err := reopened.ORM().First(&database.Notification{}, n.ID).Error; err != nil {
			t.Fatal(err)
		}

		if err := reopened.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPushRechecksServerMembership(t *testing.T) {
	f := setupPush(t)
	db := f.db.ORM()
	f.must(db.Create(&database.Spark{ID: "node", Name: "node"}).Error)
	f.must(db.Create(&database.Ember{ID: "game", Name: "game"}).Error)
	f.must(db.Create(&database.Server{ID: "game", Name: "game", SparkID: "node", EmberID: "game", Variables: map[string]string{}, Ports: []model.ServerPort{}}).Error)

	uid := int64(2)
	grant := database.ServerAccessGrant{ServerID: "game", UserID: &uid, AccessRoleID: database.OperatorRole}
	f.must(db.Create(&grant).Error)
	f.must(f.sub(uid, "other", "phone", "a"))
	f.emit("server", "game")
	f.must(db.Delete(&grant).Error)
	f.claim(f.now.Add(time.Minute), 0)
}

func TestPushQueueFailureRollsBackInbox(t *testing.T) {
	f := setupPush(t)
	f.must(f.db.ORM().Migrator().DropTable(&database.PushJob{}))

	item := database.Notification{TargetType: notification.TargetAccount, TargetID: "1", CreatedAt: f.now.Unix()}
	if err := repository.NewNotificationRepository(f.db.ORM()).Emit(t.Context(), &item, false); err == nil {
		t.Fatal("unexpected success without a durable push queue")
	}

	for _, table := range []any{&database.Notification{}, &database.NotificationRecipient{}} {
		var count int64
		f.must(f.db.ORM().Model(table).Count(&count).Error)

		if count != 0 {
			t.Fatal("partial publication after push failure")
		}
	}
}

func TestPushOutlivesIdleCookieButNeverRenewsLogin(t *testing.T) {
	f := setupPush(t)
	ctx := t.Context()

	f.must(f.sub(1, "first", "phone", "a"))
	f.must(f.sub(1, "second", "laptop", "b"))
	f.must(f.sub(2, "other", "tablet", "c"))
	auth := repository.NewAuthRepository(f.db.ORM())
	now := f.now.Add(time.Minute)
	// Both absolute and idle expiration prevent cookie use, without stopping
	// installations. Simulate time passing without sleeping or renewing a login.
	f.must(f.db.ORM().Model(&database.UserSession{}).Where("hash = ?", "first").Update("expires_at", f.now.Add(-time.Minute).Unix()).Error)
	f.must(f.db.ORM().Model(&database.UserSession{}).Where("hash = ?", "second").Update("last_seen_at", f.now.Add(-limits.SessionIdleTimeout).Unix()).Error)
	id := f.emit("account", "1")
	seen := map[string]bool{}

	for range 2 {
		d := f.claim(now, id)
		seen[d.Subscription.Endpoint] = true
		f.must(f.r.Finish(ctx, d, time.Time{}, false))
	}

	if !seen["phone"] || !seen["laptop"] {
		t.Fatal("expired installation missed notification")
	}

	for _, hash := range []string{"first", "second"} {
		if _, _, err := auth.Session(ctx, hash, f.now); !errors.Is(err, repository.ErrAuthentication) {
			t.Fatalf("push revived expired login: %v", err)
		}

		if err := f.sub(1, hash, "new", "x"); !errors.Is(err, repository.ErrPushSession) {
			t.Fatal("expired login could register")
		}
	}

	login := func(hash, previous string, uid int64) {
		t.Helper()
		f.must(auth.CreateSession(ctx, database.UserSession{Hash: hash, UserID: uid, LastSeenAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}, previous, now))
	}
	login("fresh", "", 2) // normal global expiry purge, including both owner logins

	id = f.emit("account", "1")
	f.must(auth.RevokeOwnedSession(ctx, 2, "second")) // different account cannot detach it
	login("switched", "first", 2)                     // stale previous cookie, but a different user

	d := f.claim(now, id)
	if d.Subscription.Endpoint != "laptop" {
		t.Fatal("account switch leaked a queued notification")
	}

	f.must(f.r.Finish(ctx, d, time.Time{}, false))
	f.claim(now, 0)
	f.must(auth.Revoke(ctx, "second")) // explicit logout works with a pruned session row
	f.emit("account", "1")
	f.claim(now, 0)

	id = f.emit("account", "2")
	if f.claim(now, id).Subscription.Endpoint != "tablet" {
		t.Fatal("other account's installation lost")
	}
}

func TestRevokeOtherSessionsStopsQueuedPushAfterPruning(t *testing.T) {
	f := setupPush(t)
	ctx := t.Context()
	auth := repository.NewAuthRepository(f.db.ORM())
	current := database.UserSession{Hash: "first", UserID: 1}
	now := f.now.Add(time.Minute)

	f.must(f.sub(1, "first", "current-phone", "a"))
	f.must(f.sub(1, "second", "old-phone", "b"))
	f.must(f.sub(2, "other", "tablet", "c"))
	f.must(f.db.ORM().Model(&database.UserSession{}).Where("hash = ?", "second").Update("expires_at", f.now.Unix()).Error)
	// A login on another account prunes expired sessions globally.
	f.must(auth.CreateSession(ctx, database.UserSession{Hash: "fresh", UserID: 2, LastSeenAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}, "", now))

	listed, err := auth.Sessions(ctx, current, now)
	f.must(err)

	if len(listed) != 1 || listed[0].Hash != current.Hash {
		t.Fatal("expected only the current session to be listed")
	}

	id := f.emit("account", "1")

	var queued int64
	f.must(f.db.ORM().Model(&database.PushJob{}).Where("notification_id = ?", id).Count(&queued).Error)

	if queued != 2 {
		t.Fatalf("expected both phones to have queued deliveries after expiry, got %d", queued)
	}

	otherID := f.emit("account", "2")
	f.must(auth.RevokeOtherSessions(ctx, current))

	deliver := func(notificationID int64, endpoint string) {
		t.Helper()

		d := f.claim(now, notificationID)
		if d.Subscription.Endpoint != endpoint {
			t.Fatalf("unexpected delivery to %s", d.Subscription.Endpoint)
		}

		f.must(f.r.Finish(ctx, d, time.Time{}, false))
	}
	deliver(id, "current-phone")
	deliver(otherID, "tablet")
	f.claim(now, 0)
	deliver(f.emit("account", "1"), "current-phone")
	f.claim(now, 0)
}

func TestRememberedDevicePushDoesNotRefreshOrRequireLogin(t *testing.T) {
	f := setupPush(t)
	ctx := t.Context()
	// A returning device may manage its subscription after the standard idle
	// timeout, without the push service recording interactive activity.
	lastSeen := f.now.Add(-2 * limits.SessionIdleTimeout)
	row := f.db.ORM().Model(&database.UserSession{}).Where("hash = ?", "first")
	f.must(row.Updates(map[string]any{
		"stay_signed_in": true, "last_seen_at": lastSeen.Unix(),
		"expires_at": f.now.Add(limits.PersistentSessionLifetime).Unix(),
	}).Error)
	f.must(f.sub(1, "first", "phone", "a"))

	for _, expired := range []bool{false, true} {
		if expired {
			lastSeen = f.now.Add(-limits.PersistentSessionIdleTimeout)
			f.must(row.Update("last_seen_at", lastSeen.Unix()).Error)
		}

		id := f.emit("account", "1")

		d := f.claim(f.now.Add(time.Second), id)
		if d.Subscription.Endpoint != "phone" {
			t.Fatal("notification not delivered to the enrolled phone")
		}

		f.must(f.r.Finish(ctx, d, time.Time{}, false))

		var stored database.UserSession
		f.must(f.db.ORM().Where("hash = ?", "first").Take(&stored).Error)

		if stored.LastSeenAt != lastSeen.Unix() {
			t.Fatal("background delivery extended the session")
		}
	}

	if err := f.sub(1, "first", "another-device", "b"); !errors.Is(err, repository.ErrPushSession) {
		t.Fatalf("expired remembered session enrolled another device: %v", err)
	}

	auth := repository.NewAuthRepository(f.db.ORM())
	if _, _, err := auth.Session(ctx, "first", f.now); !errors.Is(err, repository.ErrAuthentication) {
		t.Fatalf("expired remembered session still has panel access: %v", err)
	}

	f.must(auth.Revoke(ctx, "first"))
	f.emit("account", "1")
	f.claim(f.now.Add(time.Second), 0)
}

func TestPushRenewedSessionKeepsPendingDeliveryOnce(t *testing.T) {
	f := setupPush(t)
	ctx := t.Context()

	f.must(f.sub(1, "first", "phone", "a"))
	f.must(f.sub(1, "second", "laptop", "b"))
	id := f.emit("account", "1")
	auth := repository.NewAuthRepository(f.db.ORM())
	f.must(auth.CreateSession(ctx, database.UserSession{Hash: "renewed", UserID: 1, LastSeenAt: f.now.Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()}, "first", f.now))
	f.must(f.sub(1, "renewed", "phone", "a"))
	f.must(auth.RevokeOtherSessions(ctx, database.UserSession{Hash: "renewed", UserID: 1}))
	f.must(auth.Revoke(ctx, "first"))

	d := f.claim(f.now.Add(time.Minute), id)
	if d.Subscription.Endpoint != "phone" {
		t.Fatal("renewed binding did not follow device")
	}

	f.must(f.r.Finish(ctx, d, time.Time{}, false))
	f.claim(f.now.Add(time.Minute), 0)
}
