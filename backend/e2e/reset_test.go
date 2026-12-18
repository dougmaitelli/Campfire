//go:build e2e && !production

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/service/integrations"
	"campfire/internal/campfire/service/integrations/discord"
	integrationfixture "campfire/internal/devfixture/integrations"
)

func newResetRunner(t *testing.T, profile resetProfile) (*browserRunner, *httptest.Server) {
	t.Helper()

	d := integrationfixture.NewDiscord()

	return newResetRunnerWithDiscord(t, profile, d, d.Handler())
}

func newResetRunnerWithDiscord(t *testing.T, profile resetProfile, d *integrationfixture.Discord, handler http.Handler) (*browserRunner, *httptest.Server) {
	t.Helper()

	provider := httptest.NewServer(handler)
	t.Cleanup(provider.Close)

	runner := &browserRunner{
		ctx: t.Context(), root: t.TempDir(), discord: d, discordAPI: provider, files: http.NotFoundHandler(),
	}
	if err := runner.reset(profile, false); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if runner.current != nil {
			if _, err := runner.current.retire(t.Context(), false); err != nil {
				t.Error(err)
			}
		}
	})

	host := httptest.NewUnstartedServer(runner)
	host.Config.ConnContext = withClientConn
	host.Start()
	t.Cleanup(host.Close)

	return runner, host
}

type integrationAdmin struct{}

func (integrationAdmin) CanManageIntegrations() bool { return true }

func TestResetClearsDiscordSendCooldown(t *testing.T) {
	d := integrationfixture.NewDiscord()
	api := d.Handler()
	// A long provider delay keeps the regression independent of reset duration.
	var limited atomic.Bool
	provider := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && req.URL.Path == "/channels/400/messages" && !limited.Swap(true) {
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}

		api.ServeHTTP(w, req)
	})
	runner, _ := newResetRunnerWithDiscord(t, normalProfile, d, provider)
	send := func() error {
		t.Helper()

		setup := runner.current.panel.Integrations
		admin := integrationAdmin{}
		if _, err := setup.Save(t.Context(), admin, integrations.DiscordIntegrationInput{
			Enabled: true, GuildID: "200", Token: integrationfixture.DiscordToken,
		}); err != nil {
			t.Fatal(err)
		}

		return setup.Test(t.Context(), admin, "400")
	}

	var limit *discord.Failure
	if err := send(); !errors.As(err, &limit) || limit.RetryAfter < time.Hour {
		t.Fatalf("first send did not receive the provider cooldown: %v", err)
	}
	if err := runner.reset(normalProfile, false); err != nil {
		t.Fatal(err)
	}
	if err := send(); err != nil {
		t.Fatalf("new generation could not send to the same channel: %v", err)
	}
}

func loginClient(t *testing.T, host *httptest.Server, username string) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: host.Client().Transport, Jar: jar}
	body := fmt.Sprintf(`{"username":%q,"password":"Campfire-E2E-Password1!"}`, username)

	loginReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, host.URL+"/api/v1/auth/login", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}

	loginReq.Header.Set("Content-Type", "application/json")

	login, err := client.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}

	_ = login.Body.Close()
	if login.StatusCode != http.StatusOK {
		t.Fatalf("%s login: %s", username, login.Status)
	}

	return client
}

func expectPanelStatus(t *testing.T, client *http.Client, url string, status int) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}

	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = response.Body.Close()
	if response.StatusCode != status {
		t.Fatalf("GET %s: got %s, want %d", url, response.Status, status)
	}
}

func requestReset(t *testing.T, runner *browserRunner, query string, status int) {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/__test/reset"+query, nil)
	req.Header.Set("X-Campfire-E2E", "reset")
	response := httptest.NewRecorder()
	runner.ServeHTTP(response, req)
	if response.Code != status {
		t.Fatalf("reset%s: got %d, want %d: %s", query, response.Code, status, response.Body)
	}
}

func TestResetRejectsInvalidProfileWithoutRetiring(t *testing.T) {
	runner, host := newResetRunner(t, normalProfile)
	client := loginClient(t, host, "admin")
	world := runner.current

	for _, query := range []string{"?profile=typo", "?profile=normal&profile=typo", "?profile=%ZZ"} {
		requestReset(t, runner, query, http.StatusBadRequest)
		if runner.current != world || world.retiring.Err() != nil {
			t.Fatalf("reset%s retired the active generation", query)
		}

		expectPanelStatus(t, client, host.URL+"/api/v1/users", http.StatusOK)
	}
}

func TestResetProfileInventoryAndClocks(t *testing.T) {
	runner, host := newResetRunner(t, emptyProfile)
	for _, tc := range []struct {
		name      string
		query     string
		populated bool
		wallClock bool
	}{
		{name: "default", populated: true},
		{name: "empty", query: "?profile=empty"},
		{name: "normal", query: "?profile=normal", populated: true},
		{name: "launch", query: "?profile=launch", wallClock: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := time.Now().Unix()
			requestReset(t, runner, tc.query, http.StatusNoContent)
			loginClient(t, host, "admin")

			db := runner.current.db.ORM().WithContext(t.Context())
			var servers int64
			if err := db.Model(&database.Server{}).Count(&servers).Error; err != nil {
				t.Fatal(err)
			}
			if (servers != 0) != tc.populated {
				t.Fatalf("unexpected inventory: %d servers", servers)
			}

			var account database.User
			if err := db.Where("username = ?", "alex").Take(&account).Error; err != nil {
				t.Fatal(err)
			}

			var login database.AuditEvent
			if err := db.Where("action = ?", "auth.login").Take(&login).Error; err != nil {
				t.Fatal(err)
			}

			earliest, latest := fixed.Unix(), fixed.Unix()
			if tc.wallClock {
				earliest, latest = before, time.Now().Unix()
			}
			for _, stamp := range []int64{account.CreatedAt, login.CreatedAt} {
				if stamp < earliest || stamp > latest {
					t.Fatalf("seed=%d, login=%d; want timestamps in [%d, %d]", account.CreatedAt, login.CreatedAt, earliest, latest)
				}
			}
		})
	}
}

func TestResetDrainsLiveConsoleAndKeepsSession(t *testing.T) {
	runner, host := newResetRunner(t, normalProfile)

	oldDir := runner.current.dir
	if info, err := os.Stat(oldDir); err != nil || !info.IsDir() {
		t.Fatalf("missing initial generation %q: %v", oldDir, err)
	}

	client := loginClient(t, host, "admin")
	observer := loginClient(t, host, "observer")
	expectPanelStatus(t, observer, host.URL+"/api/v1/users", http.StatusForbidden)

	streamCtx, cancelStream := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancelStream()

	streamReq, err := http.NewRequestWithContext(streamCtx, http.MethodGet, host.URL+"/api/v1/servers/survival/console/stream", nil)
	if err != nil {
		t.Fatal(err)
	}

	stream, err := client.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = stream.Body.Close() }()

	scanner := bufio.NewScanner(stream.Body)
	for scanner.Scan() {
		if scanner.Text() == "event: ready" {
			break
		}
	}

	if scanner.Text() != "event: ready" {
		t.Fatalf("console failed to subscribe: %s (%v)", stream.Status, scanner.Err())
	}

	// Keep the old response open without reading from it while requesting a
	// new world. Reset cannot depend on the browser closing its subscription.
	resetCtx, cancelReset := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelReset()

	req, err := http.NewRequestWithContext(resetCtx, http.MethodPost, host.URL+"/__test/reset?profile=launch&keep_session=true", nil)
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("X-Campfire-E2E", "reset")

	reset, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = reset.Body.Close()
	if reset.StatusCode != http.StatusNoContent {
		t.Fatal("reset:", reset.Status)
	}

	expectPanelStatus(t, observer, host.URL+"/api/v1/users", http.StatusUnauthorized)
	expectPanelStatus(t, client, host.URL+"/api/v1/users", http.StatusOK)

	if _, err := os.Stat(oldDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reset retained generation %q: %v", oldDir, err)
	}

	for scanner.Scan() {
	}

	if streamCtx.Err() != nil {
		t.Fatal("reset left old console open:", streamCtx.Err())
	}

	inventoryReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, host.URL+"/api/v1/servers", nil)
	if err != nil {
		t.Fatal(err)
	}

	inventory, err := client.Do(inventoryReq)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = inventory.Body.Close() }()

	var servers []json.RawMessage
	if inventory.StatusCode != http.StatusOK || json.NewDecoder(inventory.Body).Decode(&servers) != nil || len(servers) != 0 {
		t.Fatalf("expected newly authenticated empty launch inventory; got %s: %s", inventory.Status, servers)
	}
}

func TestResetDrainsAdmittedFileList(t *testing.T) {
	runner, host := newResetRunner(t, normalProfile)
	client := loginClient(t, host, "admin")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	sessionReq, err := http.NewRequestWithContext(ctx, http.MethodGet, host.URL+"/api/v1/auth/session", nil)
	if err != nil {
		t.Fatal(err)
	}

	session, err := client.Do(sessionReq)
	if err != nil {
		t.Fatal(err)
	}

	var auth struct {
		CSRF string `json:"csrf_token"`
	}

	defer func() { _ = session.Body.Close() }()

	if err := json.NewDecoder(session.Body).Decode(&auth); err != nil {
		t.Fatal(err)
	}

	// Hold the authenticated file request immediately after admission. Only
	// dispatch it to the API once reset is already draining this generation.
	old := runner.current
	handler := old.handler
	admitted := make(chan struct{})
	old.handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		close(admitted)

		select {
		case <-old.retiring.Done():
			handler.ServeHTTP(w, req)
		case <-ctx.Done():
			http.Error(w, ctx.Err().Error(), http.StatusRequestTimeout)
		}
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, host.URL+"/api/v1/servers/survival/files", strings.NewReader(`{"operation":"list","path":"."}`))
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	req.Header.Set("X-CSRF-Token", auth.CSRF)

	result := make(chan error, 1)

	go func() {
		resp, err := client.Do(req)
		if err == nil {
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != http.StatusOK {
				err = fmt.Errorf("file list: %s", resp.Status)
			}
		}

		result <- err
	}()

	select {
	case <-admitted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if err := runner.reset(normalProfile, false); err != nil {
		t.Fatal(err)
	}

	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

// net.Pipe has no send buffer, so the first archive chunk blocks until the
// runner interrupts the socket. ResponseController deadlines reach that socket.
type downloadResponse struct {
	*httptest.ResponseRecorder
	net.Conn
	writeErr error
}

func (w *downloadResponse) Write(p []byte) (int, error) {
	n, err := w.Conn.Write(p)
	w.writeErr = err

	return n, err
}

func TestResetInterruptsStalledBackupDownload(t *testing.T) {
	runner, host := newResetRunner(t, normalProfile)
	client := loginClient(t, host, "admin")

	conn, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	defer func() { _ = conn.Close() }()

	url := host.URL + "/api/v1/servers/survival/backups/mock-nightly.tar.gz"

	req := httptest.NewRequestWithContext(withClientConn(t.Context(), conn), http.MethodGet, url, nil)
	for _, cookie := range client.Jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}

	old := runner.current
	handler := old.handler
	admitted := make(chan struct{})
	ended := make(chan error, 1)
	old.handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		close(admitted)
		<-old.retiring.Done()
		// Fetch the first chunk and set the download's 45-minute write
		// deadline only after reset has stopped admission.
		handler.ServeHTTP(w, req)

		ended <- req.Context().Err()
	})

	response := &downloadResponse{ResponseRecorder: httptest.NewRecorder(), Conn: conn}
	go runner.ServeHTTP(response, req)

	<-admitted

	// A regression must fail the test, not hang until the download timeout.
	watchdog := time.AfterFunc(10*time.Second, func() { _ = peer.Close() })
	defer watchdog.Stop()

	if err := runner.reset(normalProfile, false); err != nil {
		t.Fatal(err)
	}

	if !watchdog.Stop() {
		t.Fatal("reset waited for the stalled client to disconnect")
	}

	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatalf("download context at handler exit: %v", err)
	}

	if got := response.Header().Get("Content-Type"); got != "application/gzip" || response.writeErr == nil {
		t.Fatalf("expected interrupted backup write, got %q with error %v", got, response.writeErr)
	}
}

func TestResetDoesNotRebindRenamedOrUnseededAccounts(t *testing.T) {
	runner, host := newResetRunner(t, emptyProfile)
	db := runner.current.db.ORM().WithContext(t.Context())

	var alex database.User
	if err := db.Where("username = ?", "alex").Take(&alex).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Model(&alex).Update("username", "former-alex").Error; err != nil {
		t.Fatal(err)
	}

	// This new account has both the name and numeric ID the next profile
	// will give its seeded observer. It must not inherit that identity.
	guest := database.User{Username: "observer", RoleID: database.UserRole, PasswordHash: alex.PasswordHash, CredentialVersion: 1}
	if err := db.Omit("Role").Create(&guest).Error; err != nil {
		t.Fatal(err)
	}

	renamed := loginClient(t, host, "former-alex")
	unseeded := loginClient(t, host, "observer")
	endpoint := host.URL + "/api/v1/auth/sessions"
	expectPanelStatus(t, renamed, endpoint, http.StatusOK)
	expectPanelStatus(t, unseeded, endpoint, http.StatusOK)

	if err := runner.reset(normalProfile, true); err != nil {
		t.Fatal(err)
	}

	var observer database.User
	if err := runner.current.db.ORM().WithContext(t.Context()).Where("username = ?", "observer").Take(&observer).Error; err != nil {
		t.Fatal(err)
	}

	if observer.ID != guest.ID {
		t.Fatalf("expected the new observer to reuse ID %d; got %d", guest.ID, observer.ID)
	}

	expectPanelStatus(t, renamed, endpoint, http.StatusUnauthorized)
	expectPanelStatus(t, unseeded, endpoint, http.StatusUnauthorized)
	expectPanelStatus(t, loginClient(t, host, "observer"), endpoint, http.StatusOK)
}
