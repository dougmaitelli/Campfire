package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/notification"
	"campfire/internal/campfire/pagination"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

type notificationRuntime struct {
	usage   model.ResourceUsage
	running *model.RunningResources
	fail    bool
}

func (*notificationRuntime) Deploy(_ context.Context, _ string, input model.Deployment) (model.ConfigurationReceipt, error) {
	return model.ConfigurationReceipt{ServerID: input.ServerID, Revision: model.DeploymentHash(input)}, nil
}
func (r *notificationRuntime) Action(_ context.Context, _ string, q model.RuntimeRequest) (model.RuntimeStatus, error) {
	if r.fail {
		return model.RuntimeStatus{}, errors.New("unavailable")
	}

	return model.RuntimeStatus{ServerID: q.ServerID, Metrics: &r.usage, RunningResources: r.running}, nil
}

func TestAlertTransitionsAreSustainedAndUnknownDoesNotRecover(t *testing.T) {
	state := database.AlertState{}
	for _, now := range []int64{100, 160} {
		if result := transitionAlert(&state, 1, now, 120, 100); result {
			t.Fatal("alert did not wait", result)
		}
	}

	if result := transitionAlert(&state, 1, 220, 120, 100); !result || !state.Active {
		t.Fatal("sustained alert missing", result)
	}

	if result := transitionAlert(&state, 1, 230, 120, 100); result {
		t.Fatal("active alert repeated")
	}

	if result := transitionAlert(&state, -1, 240, 120, 100); result || !state.Active {
		t.Fatal("unknown sample recovered alert")
	}

	if result := transitionAlert(&state, 0, 250, 120, 100); result {
		t.Fatal("recovery did not wait")
	}

	if result := transitionAlert(&state, 0, 450, 120, 100); result {
		t.Fatal("observation gap counted toward recovery")
	}

	if result := transitionAlert(&state, 0, 510, 120, 100); result {
		t.Fatal(result)
	}

	if result := transitionAlert(&state, 0, 570, 120, 100); !result || state.Active {
		t.Fatal("recovery missing", result)
	}
}

func TestCollectionCreatesPersistentNotificationsWithoutApprise(t *testing.T) {
	activity, db, _, owner := activityFixture(t)
	deployment := activity.lifecycle
	online := &activityConnectivity{}
	online.online.Store(true)
	deployment.Sparks.connectivity = online

	// The larger saved allocation must not silence alerts on the running container.
	saved := database.Server{CPULimit: 4, MemoryMB: 256, DiskMB: 2048}
	if err := db.ORM().Model(&database.Server{}).Where("id = ?", "game").Updates(saved).Error; err != nil {
		t.Fatal(err)
	}

	runtime := &notificationRuntime{
		running: &model.RunningResources{CPULimit: 2, MemoryMB: 128, DiskMB: new(int64(1024))},
		usage:   model.ResourceUsage{ServerID: "game", State: "running", CPUPercent: new(float64(190)), MemoryBytes: new(int64(120 * 1048576)), DiskBytes: new(int64(950 * 1048576)), SampledAt: time.Now().Unix(), DiskSampledAt: time.Now().Unix(), DiskQuotaEnforced: true},
	}
	deployment.History.metrics = runtime
	service := NewNotificationService(repository.NewNotificationRepository(db.ORM()), deployment, activity.auth)
	service.Config.Duration = 0
	deployment.History.Notifications = service

	ctx := context.Background()
	if err := deployment.History.Collect(ctx); err != nil {
		t.Fatal(err)
	}

	request := pagination.Request{Page: 1, Size: pagination.DefaultSize}

	messages, err := service.Page(ctx, owner, false, request)
	if err != nil || len(messages.Items) != 3 {
		t.Fatal("resource alerts missing", len(messages.Items), err)
	}

	reader, err := activity.principal(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}

	reader.Language = "pt"

	translated, err := service.Page(ctx, reader, false, request)
	if err != nil || len(translated.Items) != len(messages.Items) {
		t.Fatal(translated, err)
	}

	for i, n := range translated.Items {
		if n.ID != messages.Items[i].ID || n.Title == messages.Items[i].Title || n.Body == "" || n.Body == messages.Items[i].Body {
			t.Fatal("shared alert not localized for reader", n)
		}
	}

	foundCPU := false

	for _, item := range messages.Items {
		if strings.Contains(item.Body, "CPU usage is 95.0%") {
			foundCPU = true
		}
	}

	if !foundCPU {
		t.Fatal("CPU was not normalized to its two-core allocation")
	}

	restarted := NewNotificationService(service.Store, deployment, activity.auth)

	restarted.Config = service.Config
	deployment.History.Notifications = restarted

	if err := deployment.History.Collect(ctx); err != nil {
		t.Fatal(err)
	}

	messages, err = restarted.Page(ctx, owner, false, request)
	if err != nil || len(messages.Items) != 3 {
		t.Fatal("restart duplicated active alerts", len(messages.Items), err)
	}

	runtime.usage.CPUPercent = nil
	runtime.usage.MemoryBytes = nil
	runtime.usage.DiskBytes = nil

	if err := deployment.History.Collect(ctx); err != nil {
		t.Fatal(err)
	}

	messages, err = restarted.Page(ctx, owner, false, request)
	if err != nil || len(messages.Items) != 3 {
		t.Fatal("missing samples caused false recovery", len(messages.Items), err)
	}

	runtime.usage.CPUPercent = new(float64(50))
	runtime.usage.MemoryBytes = new(int64(1))
	runtime.usage.DiskBytes = new(int64(1))

	if err := deployment.History.Collect(ctx); err != nil {
		t.Fatal(err)
	}

	messages, err = restarted.Page(ctx, owner, false, request)
	if err != nil || len(messages.Items) != 6 {
		t.Fatal("recovery messages missing", len(messages.Items), err)
	}

	online.online.Store(false)

	if err := deployment.History.Collect(ctx); err != nil {
		t.Fatal(err)
	}

	messages, err = restarted.Page(ctx, owner, false, request)
	if err != nil || len(messages.Items) != 7 {
		t.Fatal("server availability alert missing or Spark information leaked", len(messages.Items), err)
	}

	adminMessages, err := restarted.Page(ctx, Principal{UserID: 1, Admin: true}, false, request)
	if err != nil || len(adminMessages.Items) != 8 {
		t.Fatal("administrator did not receive Spark and server alerts", len(adminMessages.Items), err)
	}

	pending, failed, err := service.Store.DeliveryCounts(ctx)
	if err != nil || pending != 0 || failed != 0 {
		t.Fatal("disabled Apprise queued work", pending, failed, err)
	}
}

func TestFailedCollectionDoesNotEvaluateCachedResources(t *testing.T) {
	activity, db, _, owner := activityFixture(t)
	deployment := activity.lifecycle
	online := &activityConnectivity{}
	online.online.Store(true)
	deployment.Sparks.connectivity = online
	runtime := &notificationRuntime{usage: model.ResourceUsage{ServerID: "game", State: "running", CPUPercent: new(float64(190)), SampledAt: time.Now().Unix(), DiskQuotaEnforced: true}}
	deployment.History.metrics = runtime

	if err := deployment.History.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}

	notifications := NewNotificationService(repository.NewNotificationRepository(db.ORM()), deployment, activity.auth)
	notifications.Config.Duration = 0
	deployment.History.Notifications = notifications

	if err := db.ORM().Exec("CREATE TRIGGER fail_resource_save BEFORE INSERT ON server_resource_samples BEGIN SELECT RAISE(FAIL, 'resource save failed'); END").Error; err != nil {
		t.Fatal(err)
	}

	if err := deployment.History.Collect(t.Context()); err == nil {
		t.Fatal("resource save failure was ignored")
	}

	request := pagination.Request{Page: 1, Size: pagination.DefaultSize}

	messages, err := notifications.Page(t.Context(), owner, false, request)
	if err != nil || len(messages.Items) != 0 {
		t.Fatal("failed collection evaluated cached measurements", len(messages.Items), err)
	}

	if err := db.ORM().Exec("DROP TRIGGER fail_resource_save").Error; err != nil {
		t.Fatal(err)
	}

	if err := deployment.History.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}

	messages, err = notifications.Page(t.Context(), owner, false, request)
	if err != nil || len(messages.Items) != 1 {
		t.Fatal("successful collection did not evaluate fresh measurements", len(messages.Items), err)
	}
}

func TestAlertObservationGapsFollowResourceInterval(t *testing.T) {
	for _, interval := range []time.Duration{10 * time.Second, time.Minute} {
		t.Run(interval.String(), func(t *testing.T) {
			activity, db, _, owner := activityFixture(t)
			deployment := activity.lifecycle
			online := &activityConnectivity{}
			online.online.Store(true)
			deployment.Sparks.connectivity = online
			deployment.History.metrics = &notificationRuntime{usage: model.ResourceUsage{ServerID: "game", State: "running", CPUPercent: new(float64(190)), SampledAt: time.Now().Unix(), DiskQuotaEnforced: true}}

			notifications := NewNotificationService(repository.NewNotificationRepository(db.ORM()), deployment, activity.auth)
			deployment.History.Interval = interval
			deployment.History.Notifications = notifications

			if err := deployment.History.Collect(t.Context()); err != nil {
				t.Fatal(err)
			}

			now := time.Now().Unix()
			if err := db.ORM().Model(&database.AlertState{}).Where("key = ?", "server:game:CPU").Updates(map[string]any{"since": now - 120, "last_observed_at": now - 100}).Error; err != nil {
				t.Fatal(err)
			}

			if err := deployment.History.Collect(t.Context()); err != nil {
				t.Fatal(err)
			}

			want := 0
			if interval == time.Minute {
				want = 1
			}

			messages, err := notifications.Page(t.Context(), owner, false, pagination.Request{Page: 1, Size: pagination.DefaultSize})
			if err != nil || len(messages.Items) != want {
				t.Fatal("alert observation gap did not follow collection interval", len(messages.Items), want, err)
			}
		})
	}
}

func TestDeletedAccountSkipsOnlyItsPersonalDelivery(t *testing.T) {
	activity, db, _, _ := activityFixture(t)
	service := NewNotificationService(repository.NewNotificationRepository(db.ORM()), activity.lifecycle, activity.auth)
	ctx := t.Context()
	titles := make(chan string, 2)

	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Title string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}

		titles <- payload.Title

		w.WriteHeader(http.StatusOK)
	}))
	defer host.Close()

	var err error

	service.Apprise, err = NewAppriseClient(AppriseConfig{URL: host.URL})
	if err != nil {
		t.Fatal(err)
	}

	personal := database.Notification{TargetType: notification.TargetAccount, TargetID: "3", Title: "Personal", Kind: notification.KindTest, Severity: notification.SeverityInfo}

	shared := database.Notification{TargetType: notification.TargetServer, TargetID: "game", Title: "Shared", Kind: notification.KindAlert, Severity: notification.SeverityWarning}
	for _, item := range []*database.Notification{&personal, &shared} {
		item.CreatedAt = time.Now().Unix()
		if err := service.Store.Emit(ctx, item, true); err != nil {
			t.Fatal(err)
		}
	}

	if err := repository.NewAccessRepository(db.ORM()).DeleteUser(ctx, 3); err != nil {
		t.Fatal(err)
	}

	if err := service.deliver(ctx); err != nil {
		t.Fatal(err)
	}

	if len(titles) != 1 || <-titles != "Campfire — Shared" {
		t.Fatal("expected only shared delivery")
	}

	var rows []database.NotificationDelivery
	if err := db.ORM().Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].NotificationID != shared.ID || rows[0].State != notification.DeliveryDelivered {
		t.Fatal(rows, err)
	}
}

func TestAppriseExpiresQueuedWorkAcrossDowntime(t *testing.T) {
	activity, db, _, _ := activityFixture(t)
	store := repository.NewNotificationRepository(db.ORM())
	s := NewNotificationService(store, activity.lifecycle, activity.auth)
	ctx := t.Context()
	now := time.Now()
	enqueue := func(at time.Time, attempts int, due time.Time) int64 {
		t.Helper()

		item := database.Notification{TargetType: notification.TargetServer, TargetID: "game", CreatedAt: at.Unix()}
		if err := store.Emit(ctx, &item, true); err != nil {
			t.Fatal(err)
		}

		if err := db.ORM().Model(&database.NotificationDelivery{}).Where("notification_id = ?", item.ID).
			Updates(map[string]any{"attempts": attempts, "next_attempt_at": due.Unix()}).Error; err != nil {
			t.Fatal(err)
		}

		return item.ID
	}
	waiting := enqueue(now.Add(-2*time.Hour), 1, now.Add(time.Hour))
	fresh := enqueue(now, 0, now)

	// Disabled destinations still need to release expired work for inbox cleanup.
	if _, err := store.ExpireDeliveries(ctx, now); err != nil {
		t.Fatal(err)
	}

	if pending, failed, err := store.DeliveryCounts(ctx); err != nil || pending != 1 || failed != 1 {
		t.Fatal("disabled queue failed to expire stale work", pending, failed, err)
	}

	old := enqueue(now.Add(-notification.DeliveryTTL-notification.SettlementTimeout), 0, now)
	exhausted := enqueue(now, notification.DeliveryAttempts, now)

	calls := make(chan struct{}, 4)

	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls <- struct{}{}

		w.WriteHeader(http.StatusOK)
	}))
	defer host.Close()

	var err error

	s.Apprise, err = NewAppriseClient(AppriseConfig{URL: host.URL})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.deliver(ctx); err != nil {
		t.Fatal(err)
	}

	if len(calls) != 1 {
		t.Fatal("expected one fresh send", len(calls))
	}

	if _, err := store.ExpireDeliveries(ctx, now); err != nil {
		t.Fatal(err)
	}

	for id, attempts := range map[int64]int{waiting: 1, old: 0, exhausted: notification.DeliveryAttempts, fresh: 1} {
		var row database.NotificationDelivery
		if err := db.ORM().Take(&row, "notification_id = ?", id).Error; err != nil || row.Attempts != attempts || row.NextAttemptAt != 0 {
			t.Fatal("wrong attempt count or next send", row, err)
		}

		want := notification.DeliveryFailed
		if id == fresh {
			want = notification.DeliveryDelivered
		}

		if row.State != want {
			t.Fatal("wrong delivery state", row, want)
		}
	}
}

func TestAppriseRejectsExcessiveRetryDelays(t *testing.T) {
	for _, header := range []string{"3600", "9999999999999999999999", time.Now().Add(2 * limits.Day).UTC().Format(http.TimeFormat)} {
		t.Run(header, func(t *testing.T) {
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", header)
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			defer host.Close()

			activity, db, _, _ := activityFixture(t)
			store := repository.NewNotificationRepository(db.ORM())
			s := NewNotificationService(store, activity.lifecycle, activity.auth)

			var err error

			s.Apprise, err = NewAppriseClient(AppriseConfig{URL: host.URL})
			if err != nil {
				t.Fatal(err)
			}

			ctx := t.Context()

			id, err := s.Test(ctx, Principal{UserID: 1, Admin: true})
			if err != nil {
				t.Fatal(err)
			}

			if err := s.deliver(ctx); err != nil {
				t.Fatal(err)
			}

			var row database.NotificationDelivery
			if err := db.ORM().Take(&row, "notification_id = ?", id).Error; err != nil || row.State != notification.DeliveryFailed || row.Attempts != 1 || row.NextAttemptAt != 0 || row.Error != "apprise returned HTTP 429" {
				t.Fatal("excessive delay did not preserve the provider failure", row, err)
			}

			if err := store.RetryDeliveries(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}

			if due, err := store.DueDeliveries(ctx, time.Now()); err != nil || len(due) != 1 || due[0].NotificationID != id {
				t.Fatal("failed notification could not be retried", due, err)
			}
		})
	}
}

func TestAppriseDeliveryExhaustsAutomatically(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer host.Close()

	activity, db, _, _ := activityFixture(t)
	s := NewNotificationService(repository.NewNotificationRepository(db.ORM()), activity.lifecycle, activity.auth)

	var err error

	s.Apprise, err = NewAppriseClient(AppriseConfig{URL: host.URL})
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()

	id, err := s.Test(ctx, Principal{UserID: 1, Admin: true})
	if err != nil {
		t.Fatal(err)
	}

	for attempt := 1; attempt <= notification.DeliveryAttempts; attempt++ {
		now := time.Now()

		if err := s.deliver(ctx); err != nil {
			t.Fatal(err)
		}

		var row database.NotificationDelivery
		if err := db.ORM().Take(&row, "notification_id = ?", id).Error; err != nil {
			t.Fatal(err)
		}

		if row.Attempts != attempt {
			t.Fatal(row)
		}

		if attempt == notification.DeliveryAttempts {
			if row.State != notification.DeliveryFailed || row.NextAttemptAt != 0 {
				t.Fatal("exhausted delivery did not stop", row)
			}

			break
		}

		if row.State != notification.DeliveryPending || row.NextAttemptAt < now.Add(10*time.Minute).Unix() {
			t.Fatal("retry ignored server cooldown", row)
		}

		if err := db.ORM().Model(&row).Update("next_attempt_at", 0).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestAppriseDeliveryIsIndependentAndDoesNotLeakCredentials(t *testing.T) {
	var payload struct {
		Title, Body, Type string
		URLs              []string `json:"urls"`
		Tags              []string `json:"tag"`
	}

	reject := true

	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected Apprise request")
		}

		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}

		if reject {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("secret response body"))

			return
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer host.Close()

	client, err := NewAppriseClient(AppriseConfig{URL: host.URL + "/notify/private-key?token=private", URLs: []string{"discord://private-target"}, Tags: []string{"admins"}})
	if err != nil {
		t.Fatal(err)
	}

	activity, db, _, _ := activityFixture(t)
	service := NewNotificationService(repository.NewNotificationRepository(db.ORM()), activity.lifecycle, activity.auth)
	service.Apprise = client
	ctx := context.Background()

	id, err := service.Test(ctx, Principal{UserID: 1, Admin: true})
	if err != nil {
		t.Fatal(err)
	}

	if err := service.deliver(ctx); err != nil {
		t.Fatal(err)
	}

	var delivery database.NotificationDelivery
	if err := db.ORM().Take(&delivery, "notification_id = ?", id).Error; err != nil {
		t.Fatal(err)
	}

	if delivery.Attempts != 1 || delivery.State != "pending" || delivery.Error != "apprise returned HTTP 503" || delivery.NextAttemptAt <= time.Now().Unix() {
		t.Fatal("retry not persisted safely", delivery.Error)
	}

	request := pagination.Request{Page: 1, Size: pagination.DefaultSize}

	messages, err := service.Page(ctx, Principal{UserID: 1, Admin: true}, false, request)
	if err != nil || len(messages.Items) != 1 || messages.Items[0].ReadAt != 0 {
		t.Fatal("external failure changed inbox", err)
	}

	if err := db.ORM().Model(&database.User{}).Where("id = ?", 1).Update("language", "pt").Error; err != nil {
		t.Fatal(err)
	}

	reject = false

	if err := db.ORM().Model(&delivery).Update("next_attempt_at", 0).Error; err != nil {
		t.Fatal(err)
	}

	if err := service.deliver(ctx); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Take(&delivery, "notification_id = ?", id).Error; err != nil {
		t.Fatal(err)
	}

	if delivery.State != "delivered" || delivery.Attempts != 2 || delivery.Error != "" || delivery.DeliveredAt == 0 {
		t.Fatal("delivery result missing", delivery.State)
	}

	localized, err := service.Page(ctx, Principal{UserID: 1, Admin: true, Language: "pt"}, false, request)
	if err != nil || len(localized.Items) != 1 || localized.Items[0].Title == messages.Items[0].Title {
		t.Fatal("expected localized inbox message", err)
	}

	if payload.Title != "Campfire — "+localized.Items[0].Title || payload.Type != "info" || len(payload.URLs) != 1 || len(payload.Tags) != 1 {
		t.Fatal("DockDash Apprise contract differs")
	}

	redirects := 0

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { redirects++; w.WriteHeader(http.StatusOK) }))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	redirectClient, err := NewAppriseClient(AppriseConfig{URL: redirect.URL})
	if err != nil {
		t.Fatal(err)
	}

	if result := redirectClient.Send(ctx, database.Notification{}); !result.Permanent || redirects != 0 {
		t.Fatal("notification credentials followed a redirect")
	}
}
