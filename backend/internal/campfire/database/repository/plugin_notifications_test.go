package repository_test

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func enableNotifier(t *testing.T, store *repository.PluginRepository, server string) plugins.Installation {
	t.Helper()

	item := plugins.Installation{
		Manifest:   plugins.Manifest{ID: "example.news", Version: "1.0.0", Permissions: []string{"events.game", plugins.PermissionNotificationsSend}},
		Generation: "original", Digest: "package", ModuleDigest: "module", State: plugins.Installed, ServerIDs: []string{server},
	}
	if err := store.Create(t.Context(), item); err != nil {
		t.Fatal(err)
	}

	return savePlugin(t, store, item, plugins.Enabled)
}

func TestPluginNotificationRecipientsAndPush(t *testing.T) {
	f := setupPush(t)
	db := f.db.ORM()
	ctx := t.Context()
	owner, viewer := int64(3), int64(2)
	grant := database.ServerAccessGrant{ServerID: "game", UserID: &viewer, AccessRoleID: database.OperatorRole}

	for _, row := range []any{
		&database.User{ID: owner, Username: "owner", RoleID: database.UserRole},
		&database.User{ID: 4, Username: "other", RoleID: database.UserRole},
		&database.User{ID: 5, Username: "disabled", RoleID: database.AdminRole, Disabled: true},
		&database.Spark{ID: "node", Name: "Node"},
		&database.Ember{ID: "game", Name: "Game"},
		&database.Server{ID: "game", Name: "Survival", OwnerUserID: &owner, SparkID: "node", EmberID: "game", Variables: map[string]string{}, Ports: []model.ServerPort{}},
		&grant,
	} {
		f.must(db.Create(row).Error)
	}

	f.must(f.sub(1, "first", "admin", "a"))
	f.must(f.sub(viewer, "other", "viewer", "b"))

	store := repository.NewPluginRepository(db)
	item := enableNotifier(t, store, "game")
	publishPluginEvent(t, f.db, gameFact("game", "join"))
	w := claimPlugin(t, store)
	result := repository.PluginResult{State: plugins.RunDelivered, Notice: &plugins.Notice{Title: "Welcome", Body: "Alex joined"}}
	_, err := store.Finish(ctx, w, result)
	f.must(err)

	if _, err := store.Finish(ctx, w, result); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("settled lease published again", err)
	}

	if runs := pluginActivity(t, store, item.Manifest.ID); len(runs) != 1 || runs[0].State != plugins.RunDelivered {
		t.Fatal("notification triggered more plugin work", runs)
	}

	var recipients []int64
	f.must(db.Model(&database.NotificationRecipient{}).Order("user_id").Pluck("user_id", &recipients).Error)

	if len(recipients) != 3 || recipients[0] != 1 || recipients[1] != viewer || recipients[2] != owner {
		t.Fatal("wrong inbox audience", recipients)
	}

	inbox := repository.NewNotificationRepository(db)
	access := repository.NotificationAccess{UserID: viewer, ServerView: true}
	messages, err := inbox.Page(ctx, access, true, pagination.Request{Page: 1, Size: pagination.DefaultSize})
	f.must(err)

	if len(messages.Items) != 1 || messages.Items[0].Kind != notification.KindPlugin || messages.Items[0].PluginID != w.PluginID || messages.Items[0].Title != "[Plugin: example.news] Survival: Welcome" || messages.Items[0].Body != "Alex joined" {
		t.Fatal("missing plugin identity or text", messages)
	}

	var jobs int64
	f.must(db.Model(&database.PushJob{}).Count(&jobs).Error)

	if jobs != 2 {
		t.Fatal("expected both devices to receive push", jobs)
	}

	f.must(db.Delete(&grant).Error)

	if count, err := inbox.Unread(ctx, access); err != nil || count != 0 {
		t.Fatal("revoked viewer retained inbox access", count, err)
	}

	now := time.Now().Add(time.Second)
	if d := f.claim(now, messages.Items[0].ID); d.Subscription.Endpoint != "admin" {
		t.Fatal("push delivered after revocation")
	}

	f.claim(now, 0)
}

func TestPluginNotificationRequiresSuccessfulAuthorizedRun(t *testing.T) {
	db, _, _ := integrationStore(t)
	store := repository.NewPluginRepository(db.ORM())
	ctx := t.Context()
	item := enableNotifier(t, store, "first")
	result := repository.PluginResult{State: plugins.RunFailed, Notice: &plugins.Notice{Title: "Ready", Body: "Server ready"}}

	publishPluginEvent(t, db, gameFact("first", "failed"))

	if _, err := store.Finish(ctx, claimPlugin(t, store), result); err != nil {
		t.Fatal(err)
	}

	result.State = plugins.RunDelivered

	publishPluginEvent(t, db, gameFact("first", "revoked"))
	w := claimPlugin(t, store)
	savePlugin(t, store, item, plugins.Disabled)

	if _, err := store.Finish(ctx, w, result); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("revoked run completed", err)
	}

	savePlugin(t, store, installPlugin(t, store, "example.other", "first"), plugins.Enabled)
	publishPluginEvent(t, db, gameFact("first", "unapproved"))

	if _, err := store.Finish(ctx, claimPlugin(t, store), result); err != nil {
		t.Fatal(err)
	}

	if runs := pluginActivity(t, store, "example.other"); len(runs) != 1 || runs[0].State != plugins.RunCancelled {
		t.Fatal("unapproved capability accepted or retryable", runs)
	}

	var count int64
	if err := db.ORM().Model(&database.Notification{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("failed or unauthorized run published", count, err)
	}
}

func TestPluginNotificationRollsBackWithRun(t *testing.T) {
	db, _, _ := integrationStore(t)
	store := repository.NewPluginRepository(db.ORM())
	enableNotifier(t, store, "first")
	publishPluginEvent(t, db, gameFact("first", "join"))
	w := claimPlugin(t, store)
	failure := errors.New("settlement failed")

	if err := db.ORM().Callback().Update().Before("gorm:update").Register("test:reject-plugin-finish", func(tx *gorm.DB) {
		if tx.Statement.Table == "plugin_runs" {
			_ = tx.AddError(failure)
		}
	}); err != nil {
		t.Fatal(err)
	}

	result := repository.PluginResult{State: plugins.RunDelivered, Notice: &plugins.Notice{Title: "Ready", Body: "Server ready"}}
	if _, err := store.Finish(t.Context(), w, result); !errors.Is(err, failure) {
		t.Fatal("expected settlement failure", err)
	}

	var count int64
	if err := db.ORM().Model(&database.Notification{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("notice escaped a rolled-back settlement", count, err)
	}

	if err := db.ORM().Callback().Update().Remove("test:reject-plugin-finish"); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Finish(t.Context(), w, result); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.Notification{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("rollback consumed the notice quota", count, err)
	}
}

func TestPluginNotificationOutcomesSurviveRenameAndSuppression(t *testing.T) {
	db, _, _ := integrationStore(t)
	store := repository.NewPluginRepository(db.ORM())
	item := enableNotifier(t, store, "first")
	send := func(eventID, title, body string, want plugins.NoticeOutcome) {
		t.Helper()
		publishPluginEvent(t, db, gameFact("first", eventID))
		w := claimPlugin(t, store)

		result := repository.PluginResult{State: plugins.RunDelivered, Notice: &plugins.Notice{Title: title, Body: body}}
		if _, err := store.Finish(t.Context(), w, result); err != nil {
			t.Fatal(err)
		}

		runs := pluginActivity(t, store, item.Manifest.ID)
		if len(runs) == 0 || runs[0].ID != w.ID || runs[0].NoticeOutcome != want || runs[0].State != plugins.RunDelivered || runs[0].CanRetry || runs[0].Error != "" {
			t.Fatal("wrong activity outcome", want, runs)
		}
	}

	send("original", "Report", "Ready", plugins.NoticeCreated)

	if err := db.ORM().Model(&database.Server{}).Where("id = ?", "first").Update("name", "Renamed").Error; err != nil {
		t.Fatal(err)
	}

	send("repeat", "Report", "Ready", plugins.NoticeDuplicate)
	send("changed", "Report", "Updated", plugins.NoticeCreated)

	for i := range 3 {
		send(strconv.Itoa(i), "News "+strconv.Itoa(i), "Ready", plugins.NoticeCreated)
	}

	send("excess", "Another", "Ready", plugins.NoticeRateLimited)
	send("duplicate-at-limit", "Report", "Ready", plugins.NoticeDuplicate)

	var messages []database.Notification
	if err := db.ORM().Order("id").Find(&messages).Error; err != nil || len(messages) != 5 ||
		messages[0].Title != "[Plugin: example.news] First: Report" || messages[1].Title != "[Plugin: example.news] Renamed: Report" {
		t.Fatal("wrong published notifications", messages, err)
	}
}

func TestPluginNotificationLimitsAndRouting(t *testing.T) {
	db, _, _ := integrationStore(t)
	ctx := t.Context()
	at := time.Unix(1800000000, 0)
	publish := func(plugin, server, title string, offset time.Duration, want bool) {
		t.Helper()

		// A fresh publisher with Apprise enabled must still enforce the same quota
		// and restrict these notices to native inbox and device delivery.
		p := repository.NewEventPublisher(db.ORM(), true)
		out, err := p.Publish(ctx, events.PluginNotificationRequested{PluginID: plugin, ServerID: server, Title: title, Body: "Details"}, at.Add(offset))

		if err != nil || (out.NotificationID != 0) != want {
			t.Fatal(plugin, server, title, offset, out, err)
		}
	}

	publish("example.news", "first", "Welcome", 0, true)
	publish("example.news", "first", "Welcome", time.Second, false)
	publish("example.news", "second", "Welcome", time.Second, true)

	for i := range 3 {
		publish("example.news", "first", strconv.Itoa(i), time.Second, true)
	}

	publish("example.news", "second", "New", 59*time.Second, false)
	publish("example.other", "first", "Welcome", 59*time.Second, true)
	publish("example.news", "second", "New", time.Minute, true)
	publish("example.news", "first", "Welcome", 5*time.Minute-time.Second, false)
	publish("example.news", "first", "Welcome", 5*time.Minute, true)

	for _, row := range []any{&database.NotificationDelivery{}, &database.IntegrationMessage{}, &database.PluginRun{}} {
		var count int64
		if err := db.ORM().Model(row).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("unexpected fan-out to %T: %d, %v", row, count, err)
		}
	}
}
