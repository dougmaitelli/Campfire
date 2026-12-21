package api_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func signedPluginWebhook(t *testing.T, path, secret, delivery, body string, stamp int64) *http.Request {
	t.Helper()

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d\n%s\n%s\n%s", stamp, delivery, path, body)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("X-Campfire-Timestamp", strconv.FormatInt(stamp, 10))
	r.Header.Set("X-Campfire-Delivery", delivery)
	r.Header.Set("X-Campfire-Signature", hex.EncodeToString(mac.Sum(nil)))

	return r
}

func TestPluginWebhookAuthenticationAndBodyLimits(t *testing.T) {
	f := newAccessFixture(t)
	_, _, input := serverFixture(t, f.admin)
	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

	var server model.Server
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
		t.Fatal(response.Code, response.Body)
	}

	const (
		manifest = `{"schema":1,"id":"test.hooks","name":"Hooks","version":"1.0.0","api_version":1,"actions":[{"id":"notify","name":"Notify","triggers":["webhook"]},{"id":"other","name":"Other","triggers":["webhook"]},{"id":"manual","name":"Manual","triggers":["manual"]}]}`
		secret   = "private-雪-webhook-key-with-32-bytes"
		body     = " {\n \"subject\": \"private-payload-雪\" }\n"
		delivery = "private-delivery_9"
	)

	ctx := t.Context()
	setup := service.NewPluginService(f.db.ORM(), t.TempDir(), nil)
	t.Cleanup(setup.Close)

	view, err := setup.Install(ctx, pluginArchive(t, manifest))
	if err != nil {
		t.Fatal(err)
	}

	id := view.Manifest.ID
	config := plugins.Config{Digest: view.Digest, ServerIDs: []string{server.ID}, Settings: map[string]string{plugins.WebhookSecretKey: secret}}

	view, err = setup.Configure(ctx, id, view.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	view, err = setup.Enable(ctx, id, view.Revision, plugins.Approval{Digest: view.Digest})
	if err != nil {
		t.Fatal(err)
	}

	panel := api.New(nil, nil, nil).WithPlugins(setup)
	admin := authenticatedTestAPI(t, f.db, panel)
	public := panel.Handler()
	path := "/api/v1/public/plugins/test.hooks/webhooks/notify/" + server.ID
	now := time.Now().Unix()
	valid := func() *http.Request { return signedPluginWebhook(t, path, secret, delivery, body, now) }
	check := func(r *http.Request, want int) {
		t.Helper()

		w := httptest.NewRecorder()
		public.ServeHTTP(w, r)

		if w.Code != want || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("webhook returned %d, want %d, response size %d", w.Code, want, w.Body.Len())
		}
	}

	expectAccess(t, f.panel, "POST", path, body, http.StatusServiceUnavailable)

	// Browser and API credentials cannot replace the sender's signature.
	_, token := createTestAPIToken(t, f.admin, `["*"]`)
	for _, handler := range []http.Handler{public, admin, bearerAPI(public, token)} {
		expectAccess(t, handler, "POST", path, body, http.StatusUnauthorized)
	}

	for _, key := range []string{"X-Campfire-Timestamp", "X-Campfire-Delivery", "X-Campfire-Signature"} {
		r := valid()
		r.Header.Add(key, r.Header.Get(key))
		check(r, http.StatusUnauthorized)

		r = valid()
		r.Header.Del(key)
		check(r, http.StatusUnauthorized)
	}

	for _, stamp := range []string{"+" + strconv.FormatInt(now, 10), "0" + strconv.FormatInt(now, 10), "9223372036854775808", "123.45"} {
		r := valid()
		r.Header.Set("X-Campfire-Timestamp", stamp)
		check(r, http.StatusUnauthorized)
	}

	for _, stamp := range []int64{now - 360, now + 360} {
		check(signedPluginWebhook(t, path, secret, delivery, body, stamp), http.StatusUnauthorized)
	}

	for _, invalid := range []string{"", "a.b", "a b", strings.Repeat("x", 129)} {
		check(signedPluginWebhook(t, path, secret, invalid, body, now), http.StatusUnauthorized)
	}

	r := valid()
	r.Header.Set("X-Campfire-Signature", strings.ToUpper(r.Header.Get("X-Campfire-Signature")))
	check(r, http.StatusUnauthorized)

	r = valid()
	r.Header.Set("X-Campfire-Delivery", "different")
	check(r, http.StatusUnauthorized)

	r = valid()
	r.Header.Set("X-Campfire-Timestamp", strconv.FormatInt(now+1, 10))
	check(r, http.StatusUnauthorized)

	r = valid()
	r.Body = io.NopCloser(strings.NewReader(strings.TrimSpace(body)))
	check(r, http.StatusUnauthorized)

	for _, target := range []string{strings.Replace(path, "/notify/", "/other/", 1), strings.Replace(path, "/notify/", "/%6eotify/", 1)} {
		r := httptest.NewRequestWithContext(ctx, "POST", target, strings.NewReader(body))
		r.Header = valid().Header
		check(r, http.StatusUnauthorized)
	}

	for _, target := range []string{strings.Replace(path, "/notify/", "/manual/", 1), strings.Replace(path, "test.hooks", "test.absent", 1), path + "unassigned"} {
		check(signedPluginWebhook(t, target, secret, delivery, body, now), http.StatusUnauthorized)
	}

	for _, invalid := range []string{"", "{} {}", "{", "\"\xff\""} {
		check(signedPluginWebhook(t, path, secret, delivery, invalid, now), http.StatusBadRequest)
	}

	limit := `"` + strings.Repeat("a", (64<<10)-2) + `"`
	for _, length := range []int64{-1, int64(len(limit)) + 1} {
		r := signedPluginWebhook(t, path, secret, delivery, limit+" ", now)
		r.ContentLength = length
		check(r, http.StatusRequestEntityTooLarge)
	}

	// Save the same configuration after the credential lookup, leaving
	// both the key and the server grant intact. A retry must still enqueue.
	edited := false

	err = f.db.ORM().Callback().Query().After("gorm:query").Register("test:edit-webhook", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*database.Plugin); !ok || edited {
			return
		}

		edited = true

		saved, err := setup.Configure(ctx, id, view.Revision, plugins.Config{Digest: view.Digest, ServerIDs: config.ServerIDs})
		if err != nil {
			t.Fatal(err)
		}

		view = saved
	})
	if err != nil {
		t.Fatal(err)
	}

	check(valid(), http.StatusServiceUnavailable)
	check(valid(), http.StatusAccepted)
	check(signedPluginWebhook(t, path, secret, delivery, `null`, now+1), http.StatusAccepted)
	check(signedPluginWebhook(t, path, secret+"wrong", delivery, body, now), http.StatusUnauthorized)
	check(signedPluginWebhook(t, path, secret, strings.Repeat("x", 128), limit, now), http.StatusAccepted)

	response = request(admin, "GET", "/api/v1/plugins/test.hooks/activity", "")
	if response.Code != http.StatusOK || strings.Count(response.Body.String(), "webhook.notify") != 2 || strings.Contains(response.Body.String(), "private-") {
		t.Fatal("webhook activity missing, duplicated or exposed private inputs", response.Code)
	}

	store := repository.NewPluginRepository(f.db.ORM())

	work, _, err := store.Claim(ctx)
	if err != nil || work == nil {
		t.Fatal("webhook not recoverable", err)
	}

	for key, want := range map[string]string{"trigger.kind": "webhook", "action.id": "notify", "action.server_id": server.ID, "webhook.delivery_id": delivery, "webhook.body": body} {
		data := make([]byte, len(want))
		if n, ok := work.Trigger.ReadInput(key, data); !ok || n != len(want) || string(data) != want {
			t.Fatal("changed webhook input", key)
		}
	}

	if n, ok := work.Trigger.ReadInput("action.run_id", nil); !ok || n == 0 || n != len(work.EventID)-len("action:") {
		t.Fatal("missing webhook invocation ID")
	}

	for _, key := range []string{"action.schedule_id", "webhook.signature", "webhook.timestamp", "webhook.headers", "setting._webhook_secret", "event.id"} {
		if _, ok := work.Trigger.ReadInput(key, nil); ok {
			t.Fatal("unexpected input", key)
		}
	}

	for i := range 28 {
		check(signedPluginWebhook(t, path, secret, strconv.Itoa(i), body, now), http.StatusAccepted)
	}

	check(signedPluginWebhook(t, path, secret, "too-many", body, now), http.StatusTooManyRequests)
	check(valid(), http.StatusAccepted)

	config.Settings[plugins.WebhookSecretKey] = secret + "rotated"

	view, err = setup.Configure(ctx, id, view.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	check(valid(), http.StatusUnauthorized)
	check(signedPluginWebhook(t, path, secret+"rotated", delivery, body, now), http.StatusAccepted)

	if _, err := setup.Disable(ctx, id, view.Revision); err != nil {
		t.Fatal(err)
	}

	check(signedPluginWebhook(t, path, secret+"rotated", delivery, body, now), http.StatusUnauthorized)
}
