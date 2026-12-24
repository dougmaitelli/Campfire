package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/app"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/settings"
)

func clearPanelEnvironment(t *testing.T) {
	t.Helper()

	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "CAMPFIRE_") {
			t.Setenv(name, "") // Restore the original value at cleanup.

			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Guard both boundaries: database.Open creates the directory before Initialize runs.
func runWithoutPanel(t *testing.T, args ...string) error {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	t.Setenv(settings.CampfireDatabase.EnvironmentName, filepath.Join(dir, "panel.db"))
	t.Setenv(settings.CampfireData.EnvironmentName, dir)

	err := RunWithOptions(t.Context(), args, StartupOptions{
		Initialize: func(context.Context, *database.Database, *service.AuthService) (app.Runtime, error) {
			t.Error("constructed runtime")
			return nil, errors.New("unexpected initialization")
		},
	})
	if _, statErr := os.Stat(dir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("startup touched state directory: %v", statErr)
	}

	return err
}

func TestPanelCommandDispatch(t *testing.T) {
	clearPanelEnvironment(t)
	t.Setenv(settings.CampfireResourceIntervalSeconds.EnvironmentName, "bad")

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--help"}, ""},
		{[]string{"--version", "--listen=bad"}, ""},
		{[]string{"--version", "extra"}, "unexpected positional arguments"},
		{[]string{"--version", "--unknown"}, "flag provided but not defined: -unknown"},
		{[]string{"--agent-tls-key=key"}, "provide both --agent-tls-cert and --agent-tls-key, or omit both for generated agent TLS"},
	} {
		if err := runWithoutPanel(t, tc.args...); (err == nil) != (tc.want == "") || err != nil && err.Error() != tc.want {
			t.Errorf("%v: got %v, want %q", tc.args, err, tc.want)
		}
	}

	// Login environment defaults are checked at flag registration, but only for the panel.
	t.Setenv(settings.CampfireDisableLocalLogin.EnvironmentName, "bad")

	if err := runWithoutPanel(t, "--version", "--disable-local-login=false"); err == nil || err.Error() != "CAMPFIRE_DISABLE_LOCAL_LOGIN must be a boolean" {
		t.Fatal(err)
	}

	for _, command := range []string{"agent-ca", "reset-2fa", "reset-password", "check-plugin"} {
		if err := runWithoutPanel(t, command, "--help"); err != nil {
			t.Errorf("%s help: %v", command, err)
		}
	}
}

func TestPanelValidationPrecedesStartup(t *testing.T) {
	clearPanelEnvironment(t)

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--sftp-listen=invalid"}, "listen for SFTP: listen tcp: address invalid: missing port in address"},
		{[]string{"--listen=127.0.0.1:65536"}, "listen for admin API: listen tcp: address 65536: invalid port"},
		{[]string{"--agent-listen=127.0.0.1:+8443"}, "cannot derive a valid agent HTTPS origin from the listener"},
		{[]string{"--agent-listen=localhost/path:8443"}, "cannot derive a valid agent HTTPS origin from the listener"},
		{[]string{"--agent-listen=user@localhost:8443"}, "cannot derive a valid agent HTTPS origin from the listener"},
		{[]string{"--resource-interval-seconds=0"}, "CAMPFIRE_RESOURCE_INTERVAL_SECONDS must be between 1 and 300"},
		{[]string{"--resource-retention-days=366"}, "CAMPFIRE_RESOURCE_RETENTION_DAYS must be between 1 and 365"},
		{[]string{"--s3-prefix=test"}, "configure backup storage: S3 endpoint or prefix requires a bucket"},
		{[]string{"--s3-bucket=backups", "--s3-endpoint=file:///invalid"}, "configure backup storage: invalid S3 endpoint"},
		{[]string{"--s3-bucket=backups", "--s3-prefix=../invalid"}, "configure backup storage: invalid S3 prefix"},
		{[]string{"--oidc-client-id=orphan"}, "OIDC issuer and client ID are required when configuring OIDC"},
		{[]string{"--oidc-issuer=https://issuer.example.test", "--oidc-client-id=test"}, "OIDC requires an explicit public URL using HTTPS (HTTP is allowed on loopback)"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			if err := runWithoutPanel(t, tc.args...); err == nil || err.Error() != tc.want {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}

	t.Setenv(settings.CampfireS3PathStyle.EnvironmentName, "bad")

	if err := runWithoutPanel(t); err == nil || err.Error() != "CAMPFIRE_S3_PATH_STYLE must be a boolean" {
		t.Fatal(err)
	}
}

func TestParsePanelConfig(t *testing.T) {
	clearPanelEnvironment(t)
	dir := filepath.Join(t.TempDir(), "state")
	t.Setenv(settings.CampfireDatabase.EnvironmentName, filepath.Join(dir, "panel.db"))
	t.Setenv(settings.CampfirePublicURL.EnvironmentName, "https://Panel.example.test:443/")
	t.Setenv(settings.CampfireResourceIntervalSeconds.EnvironmentName, "bad")
	t.Setenv(settings.CampfireS3PathStyle.EnvironmentName, "bad")
	t.Setenv(settings.CampfireMaxUploadMiB.EnvironmentName, "3")
	t.Setenv(settings.CampfireOIDCClientSecret.EnvironmentName, "test-only")

	cfg, err := parsePanelConfig(t.Context(), []string{
		"--agent-tls-cert=missing.crt", "--agent-tls-key=missing.key", "--sftp-listen=:2222",
		"--max-upload-mib=5", "--resource-interval-seconds=11", "--audit-retention-days=0",
		"--game-event-retention-days=9", "--game-event-limit=33", "--alert-health-enabled=false",
		"--oidc-issuer=https://issuer.example.test", "--oidc-client-id=test", "--oidc-auto-link-email",
		"--s3-path-style", "--s3-bucket=backups", "--apprise-url=https://notify.example.test",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.stateDir != dir || cfg.sftpKey != filepath.Join(dir, "sftp_host_key") || cfg.listen != defaultAdminListen || cfg.agentListen != defaultAgentListen || cfg.endpoint != "https://panel.example.test:8443" {
		t.Error("state or listener defaults not resolved")
	}

	if cfg.origin.URL != "https://panel.example.test" || cfg.oidc.PublicURL != "https://Panel.example.test:443/" || cfg.oidc.ClientSecret != "test-only" || !cfg.oidc.AutoLinkEmail {
		t.Error("browser origin and OIDC settings not preserved")
	}

	if cfg.maxUploadBytes != 5<<20 || cfg.retention.AuditDays != 0 || cfg.eventRetention != 9*limits.Day || cfg.eventMaximum != 33 || cfg.resourceInterval != 11*time.Second || cfg.resourceRetention != service.DefaultResourceRetention {
		t.Error("limits and retention not resolved")
	}

	if cfg.alerts.Health || cfg.apprise.URL != "https://notify.example.test" || !cfg.storage.PathStyle || cfg.storage.Bucket != "backups" {
		t.Error("notification or backup options not resolved")
	}

	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Error("parse touched persistent state")
	}

	var usage strings.Builder

	_, err = parsePanelConfig(t.Context(), []string{"--help"}, &usage)
	if !errors.Is(err, flag.ErrHelp) || !strings.Contains(usage.String(), "Usage of campfire:") || strings.Contains(usage.String(), "test-only") {
		t.Error("help missing or disclosed environment secret")
	}
}

func TestParsePanelConfigValidatesDatabaseBeforeProvider(t *testing.T) {
	clearPanelEnvironment(t)

	for _, tc := range []struct{ source, want string }{
		{"", "database must be a SQLite file path or PostgreSQL URL"},
		{"postgres://db/", "invalid PostgreSQL URL:"},
	} {
		_, err := parsePanelConfig(t.Context(), []string{"--database=" + tc.source, "--oidc-client-id=orphan"}, io.Discard)
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}
