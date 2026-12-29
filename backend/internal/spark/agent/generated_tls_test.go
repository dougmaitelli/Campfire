package agent

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/agents"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
)

func TestEnrollmentAndClientRenewalWithGeneratedServerTLS(t *testing.T) {
	for _, tc := range []struct{ host, savedURL, commandURL string }{
		{"agents.test", "https://Agents.Test:443", "https://agents.test"},
		{"192.168.1.50", "https://192.168.1.50:8443", "https://192.168.1.50:8443/"},
		{"fd00::1", "https://[FD00:0:0:0:0:0:0:1]:8443", "https://[fd00::1]:8443"},
	} {
		t.Run(tc.host, func(t *testing.T) {
			t.Parallel()
			testGeneratedServerTLS(t, tc.host, tc.savedURL, tc.commandURL)
		})
	}
}

func testGeneratedServerTLS(t *testing.T, host, savedURL, commandURL string) {
	ctx := t.Context()
	directory := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(directory, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = db.Close() })

	if err := db.ORM().Create(&database.Spark{ID: "generated-tls", Name: "Generated TLS"}).Error; err != nil {
		t.Fatal(err)
	}

	authority, err := agents.LoadAuthority(filepath.Join(directory, "spark-authority.json"))
	if err != nil {
		t.Fatal(err)
	}

	serverTLS, err := agents.LoadServerTLS(directory, []string{host})
	if err != nil {
		t.Fatal(err)
	}

	hub := agents.NewHub(repository.NewEnrollmentRepository(db.ORM()), authority).WithEnrollmentEndpoint(savedURL, serverTLS.PEM)
	t.Cleanup(hub.Close)
	config := hub.TLSConfig()
	config.GetCertificate = serverTLS.GetCertificate
	listener := &pipeListener{incoming: make(chan net.Conn), done: make(chan struct{})}
	server := &http.Server{Handler: hub.Handler(), ReadHeaderTimeout: 5 * time.Second}

	var serving sync.WaitGroup
	serving.Go(func() { _ = server.Serve(tls.NewListener(listener, config)) })

	t.Cleanup(func() { _ = server.Close(); _ = listener.Close(); serving.Wait() })

	enrollment, err := hub.CreateEnrollment(ctx, "generated-tls")
	if err != nil {
		t.Fatal(err)
	}

	trust, err := agents.ReadServerCA(directory)
	if err != nil || string(trust) != enrollment.ServerCA {
		t.Fatal("independently exported trust does not match enrollment", err)
	}

	caFile := filepath.Join(directory, "bootstrap-ca.pem")
	if err := os.WriteFile(caFile, trust, 0600); err != nil {
		t.Fatal(err)
	}

	identity, err := enrollAgent(ctx, Config{PanelURL: enrollment.AgentURL, Token: enrollment.Token, CAFile: caFile, dialContext: listener.dial})
	if err != nil {
		t.Fatal(err)
	}

	if identity.ID != "generated-tls" || !bytes.Equal(identity.ServerCA, serverTLS.PEM()) {
		t.Fatal("enrollment did not retain CA trust")
	}

	if err := os.Remove(caFile); err != nil {
		t.Fatal(err)
	}
	// Renew using only the saved identity, after the bootstrap CA file is gone.
	// X.509 timestamps have second precision; renewal must extend the old expiry.
	time.Sleep(time.Second + 10*time.Millisecond)

	renewed, err := renewAgent(ctx, identity, filepath.Join(directory, "identity.json"), listener.dial)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(renewed.ServerCA, identity.ServerCA) {
		t.Fatal("renewal lost server CA trust")
	}

	replacement, err := hub.CreateEnrollment(ctx, identity.ID)
	if err != nil {
		t.Fatal(err)
	}

	recovery := Config{DataDir: directory, Token: replacement.Token, EnrollOnly: true, dialContext: listener.dial}
	for _, other := range []string{"https://different.test", "https://" + net.JoinHostPort(host, "9443"), "http://" + host, commandURL + "/other"} {
		recovery.PanelURL = other
		if err := Run(ctx, recovery); err == nil {
			t.Fatalf("accepted re-enrollment at %s", other)
		}
	}

	recovery.PanelURL = commandURL
	if err := Run(ctx, recovery); err != nil {
		t.Fatalf("re-enroll saved %s using %s: %v", savedURL, commandURL, err)
	}

	data, err := os.ReadFile(filepath.Join(directory, "identity.json"))
	if err != nil {
		t.Fatal(err)
	}

	var updated agentIdentity
	if err := json.Unmarshal(data, &updated); err != nil {
		t.Fatal(err)
	}

	if updated.ID != renewed.ID || updated.PanelURL != savedURL || bytes.Equal(updated.Certificate, renewed.Certificate) {
		t.Fatal("re-enrollment must rotate credentials without changing the saved Spark or endpoint")
	}

	// Replacing the public hostname cannot bypass normal hostname verification.
	updated.PanelURL = "https://unconfigured.test:8443"
	if _, err := renewAgent(ctx, updated, filepath.Join(directory, "identity.json"), listener.dial); err == nil {
		t.Fatal("accepted a server with the wrong hostname")
	}
}
