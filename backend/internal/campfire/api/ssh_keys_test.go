package api_test

import (
	"campfire/internal/campfire/database"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestSSHKeysArePersonalSessionCredentials(t *testing.T) {
	f := newAccessFixture(t)
	_, browser := f.user("ssh-owner", database.UserRole)

	const path = "/api/v1/auth/profile/ssh-keys"

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}

	body := fmt.Sprintf(`{"name":"laptop","public_key":%q}`, string(ssh.MarshalAuthorizedKey(key)))
	res := request(browser, "POST", path, body)

	var item database.UserSSHKey
	if res.Code != 201 || json.Unmarshal(res.Body.Bytes(), &item) != nil || item.Fingerprint != ssh.FingerprintSHA256(key) {
		t.Fatal(res.Code, res.Body)
	}

	target := fmt.Sprintf("%s/%d", path, item.ID)
	expectAccess(t, f.admin, "DELETE", target, "", 404)

	if list := request(f.admin, "GET", path, ""); list.Code != 200 || list.Body.String() != "[]\n" {
		t.Fatal(list.Code, list.Body)
	}

	_, secret := createTestAPIToken(t, browser, `["*"]`)

	bearer := bearerAPI(f.panel, secret)
	for _, op := range []struct{ method, path, body string }{{"GET", path, ""}, {"POST", path, body}, {"DELETE", target, ""}} {
		expectAccess(t, bearer, op.method, op.path, op.body, http.StatusForbidden)
	}

	expectAccess(t, browser, "DELETE", target, "", 204)
}
