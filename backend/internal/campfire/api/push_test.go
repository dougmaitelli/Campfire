package api_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"campfire/internal/campfire/api"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
)

func TestProfilePushSubscriptionsArePrivateAndSessionBound(t *testing.T) {
	const (
		path     = "/api/v1/auth/profile/push"
		endpoint = "https://fcm.googleapis.com/fcm/send/private-device-token"
	)

	f := newAccessFixture(t)
	push := service.NewPushService(repository.NewPushRepository(f.db.ORM()), t.TempDir(), "https://panel.example.test")
	panel := api.New(nil, nil, nil).WithPush(push)
	admin := authenticatedTestAPI(t, f.db, panel)
	f.panel = panel.Handler()
	user, browser := f.user("device-owner", database.UserRole)

	response := request(browser, "GET", path, "")

	var key struct {
		PublicKey string `json:"public_key"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &key); err != nil || response.Code != http.StatusOK {
		t.Fatal("cannot obtain application-server key", response.Code, response.Body)
	}

	public, err := base64.RawURLEncoding.DecodeString(key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := ecdh.P256().NewPublicKey(public); err != nil {
		t.Fatal(err)
	}

	client, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	sub := fmt.Sprintf(`{"endpoint":%q,"keys":{"p256dh":%q,"auth":"MDEyMzQ1Njc4OWFiY2RlZg"}}`, endpoint, base64.RawURLEncoding.EncodeToString(client.PublicKey().Bytes()))
	remove := fmt.Sprintf(`{"endpoint":%q}`, endpoint)
	expectAccess(t, browser, "PUT", path, strings.Replace(sub, endpoint, "http://127.0.0.1/private", 1), http.StatusBadRequest)
	expectAccess(t, browser, "PUT", path, sub, http.StatusNoContent)
	expectAccess(t, browser, "PUT", path, sub, http.StatusNoContent)
	expectAccess(t, admin, "DELETE", path, remove, http.StatusNoContent)
	expectAccess(t, admin, "PUT", path, sub, http.StatusConflict)

	_, preview := previewAs(t, admin, user.ID)

	_, raw := createTestAPIToken(t, f.admin, `["*"]`)
	for _, actor := range []http.Handler{preview, bearerAPI(f.panel, raw)} {
		expectAccess(t, actor, "GET", path, "", http.StatusForbidden)
		expectAccess(t, actor, "PUT", path, sub, http.StatusForbidden)
		expectAccess(t, actor, "DELETE", path, remove, http.StatusForbidden)
	}

	// Only the owner's device can release its registration.
	expectAccess(t, browser, "DELETE", path, remove, http.StatusNoContent)
	expectAccess(t, admin, "PUT", path, sub, http.StatusNoContent)
	expectAccess(t, f.panel, "PUT", path, sub, http.StatusUnauthorized)
}
