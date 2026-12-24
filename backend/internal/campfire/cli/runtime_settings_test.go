package cli

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/backupstorage"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/cliutil"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/settings"
)

var runtimeSettingCases = []struct {
	setting cliutil.Setting
	env     string
	flag    string
}{
	{settings.CampfireResourceIntervalSeconds, "20", "30"},
	{settings.CampfireResourceRetentionDays, "60", "90"},
	{settings.CampfireAlertCPUPercent, "80", "70"},
	{settings.CampfireAlertMemoryPercent, "81", "71"},
	{settings.CampfireAlertDiskPercent, "82", "72"},
	{settings.CampfireAlertDurationSeconds, "60", "45"},
	{settings.CampfireAlertHealthEnabled, "false", "true"},
	{settings.CampfireAppriseURL, "https://example.com/notify/env", "https://example.com/notify/flag"},
	{settings.CampfireAppriseURLs, "json://env", "json://flag"},
	{settings.CampfireAppriseTags, "env", "flag"},
	{settings.CampfireS3Bucket, "env-bucket", "flag-bucket"},
	{settings.CampfireS3Region, "us-west-1", "us-west-2"},
	{settings.CampfireS3Endpoint, "https://env.example.com", "https://flag.example.com"},
	{settings.CampfireS3Prefix, "env-prefix", "flag-prefix"},
	{settings.CampfireS3PathStyle, "true", "false"},
}

func runtimeTestOptions(t *testing.T, args ...string) *runtimeOptions {
	t.Helper()

	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	opts := registerRuntimeSettings(flags)

	if err := flags.Parse(args); err != nil {
		t.Fatal(err)
	}

	return opts
}

func TestRuntimeSettingDefaultsAndPrecedence(t *testing.T) {
	clearPanelEnvironment(t)

	check := func(args []string, interval, retention time.Duration, alerts service.AlertConfig, apprise service.AppriseConfig, storage backupstorage.Config) {
		t.Helper()

		cfg, err := parsePanelConfig(t.Context(), args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}

		if cfg.resourceInterval != interval || cfg.resourceRetention != retention {
			t.Errorf("resource interval/retention = %v/%v, want %v/%v", cfg.resourceInterval, cfg.resourceRetention, interval, retention)
		}

		if cfg.alerts != alerts {
			t.Errorf("alerts = %+v, want %+v", cfg.alerts, alerts)
		}

		if !reflect.DeepEqual(cfg.apprise, apprise) {
			t.Errorf("Apprise = %+v, want %+v", cfg.apprise, apprise)
		}

		if cfg.storage != storage {
			t.Errorf("storage = %+v, want %+v", cfg.storage, storage)
		}
	}

	check(nil, 10*time.Second, 30*limits.Day,
		service.AlertConfig{CPUPercent: 90, MemoryPercent: 90, DiskPercent: 90, Duration: 120 * time.Second, Health: true},
		service.AppriseConfig{URLs: []string{}, Tags: []string{}},
		backupstorage.Config{Region: "us-east-1"})

	args := make([]string, 0, len(runtimeSettingCases))
	for _, item := range runtimeSettingCases {
		t.Setenv(item.setting.EnvironmentName, item.env)
		args = append(args, "--"+item.setting.FlagName+"="+item.flag)
	}

	check(nil, 20*time.Second, 60*limits.Day,
		service.AlertConfig{CPUPercent: 80, MemoryPercent: 81, DiskPercent: 82, Duration: 60 * time.Second, Health: false},
		service.AppriseConfig{URL: "https://example.com/notify/env", URLs: []string{"json://env"}, Tags: []string{"env"}},
		backupstorage.Config{Bucket: "env-bucket", Region: "us-west-1", Endpoint: "https://env.example.com", Prefix: "env-prefix", PathStyle: true})
	check(args, 30*time.Second, 90*limits.Day,
		service.AlertConfig{CPUPercent: 70, MemoryPercent: 71, DiskPercent: 72, Duration: 45 * time.Second, Health: true},
		service.AppriseConfig{URL: "https://example.com/notify/flag", URLs: []string{"json://flag"}, Tags: []string{"flag"}},
		backupstorage.Config{Bucket: "flag-bucket", Region: "us-west-2", Endpoint: "https://flag.example.com", Prefix: "flag-prefix", PathStyle: false})
}

func TestRuntimeSettingsKeepRegisteredEnvironment(t *testing.T) {
	clearPanelEnvironment(t)
	t.Setenv(settings.CampfireResourceIntervalSeconds.EnvironmentName, "15")
	t.Setenv(settings.CampfireAlertHealthEnabled.EnvironmentName, "false")
	t.Setenv(settings.CampfireS3Bucket.EnvironmentName, "registered")

	opts := runtimeTestOptions(t)
	t.Setenv(settings.CampfireResourceIntervalSeconds.EnvironmentName, "bad")
	t.Setenv(settings.CampfireAlertHealthEnabled.EnvironmentName, "bad")
	t.Setenv(settings.CampfireS3Bucket.EnvironmentName, "changed")

	if interval, _, err := opts.resourceHistoryConfig(); err != nil || interval != 15*time.Second {
		t.Fatal(interval, err)
	}

	if alerts, _, err := opts.notificationConfig(); err != nil || alerts.Health {
		t.Fatal(alerts, err)
	}

	if storage, err := opts.backupStorageConfig(); err != nil || storage.Bucket != "registered" {
		t.Fatal(storage, err)
	}
}

func TestAppriseFlagsReachDelivery(t *testing.T) {
	type notificationPayload struct {
		URLs []string `json:"urls"`
		Tags []string `json:"tag"`
	}

	messages := make(chan notificationPayload, 1)

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload notificationPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}

		messages <- payload

		w.WriteHeader(http.StatusNoContent)
	}))
	defer remote.Close()

	opts := runtimeTestOptions(t, "--apprise-url="+remote.URL, "--apprise-urls=json://one, json://two", "--apprise-tags= admins, games ")

	_, apprise, err := opts.notificationConfig()
	if err != nil {
		t.Fatal(err)
	}

	client, err := service.NewAppriseClient(apprise)
	if err != nil || client == nil {
		t.Fatal(client, err)
	}

	if result := client.Send(t.Context(), database.Notification{Title: "Test"}); result.Error != "" {
		t.Fatal(result.Error)
	}

	payload := <-messages
	if !reflect.DeepEqual(payload.URLs, []string{"json://one", "json://two"}) || !reflect.DeepEqual(payload.Tags, []string{"admins", "games"}) {
		t.Fatal("Apprise routing flags not delivered", payload)
	}
}

func TestRuntimeBooleanValidationOrder(t *testing.T) {
	clearPanelEnvironment(t)
	t.Setenv(settings.CampfireAlertHealthEnabled.EnvironmentName, "bad")
	t.Setenv(settings.CampfireS3PathStyle.EnvironmentName, "bad")

	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "CAMPFIRE_ALERT_HEALTH_ENABLED must be a boolean"},
		{[]string{"--alert-health-enabled=false"}, "CAMPFIRE_S3_PATH_STYLE must be a boolean"},
		{[]string{"--version"}, ""},
		{[]string{"--version", "--alert-health-enabled=bad"}, "invalid boolean value"},
		{[]string{"--version", "--s3-path-style=bad"}, "invalid boolean value"},
	} {
		_, err := parsePanelConfig(t.Context(), tc.args, io.Discard)
		if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestRuntimeFlagValidation(t *testing.T) {
	clearPanelEnvironment(t)

	for _, arg := range []string{
		"--resource-interval-seconds=0", "--resource-retention-days=366",
		"--alert-cpu-percent=NaN", "--alert-memory-percent=101",
		"--alert-disk-percent=-1", "--alert-duration-seconds=-1",
		"--apprise-url=file:///private", "--alert-health-enabled=bad", "--s3-path-style=bad",
	} {
		t.Run(arg, func(t *testing.T) {
			if _, err := parsePanelConfig(t.Context(), []string{arg}, io.Discard); err == nil {
				t.Fatal("invalid CLI value accepted")
			}
		})
	}
}

func TestRuntimeFlagsOverrideInvalidEnvironmentAndAllowEmptyValues(t *testing.T) {
	t.Setenv(settings.CampfireResourceIntervalSeconds.EnvironmentName, "bad")
	t.Setenv(settings.CampfireResourceRetentionDays.EnvironmentName, "30")
	t.Setenv(settings.CampfireAlertCPUPercent.EnvironmentName, "bad")
	t.Setenv(settings.CampfireAlertHealthEnabled.EnvironmentName, "bad")
	t.Setenv(settings.CampfireS3PathStyle.EnvironmentName, "bad")
	t.Setenv(settings.CampfireS3Bucket.EnvironmentName, "env-bucket")
	t.Setenv(settings.CampfireAppriseURL.EnvironmentName, "file:///invalid")

	opts := runtimeTestOptions(t, "--resource-interval-seconds=10", "--alert-cpu-percent=0", "--alert-health-enabled", "--s3-path-style=false", "--s3-bucket=", "--apprise-url=")
	if _, _, err := opts.resourceHistoryConfig(); err != nil {
		t.Fatal(err)
	}

	alerts, apprise, err := opts.notificationConfig()
	if err != nil || !alerts.Health || alerts.CPUPercent != 0 || apprise.URL != "" {
		t.Fatal(alerts, err)
	}

	storage, err := opts.backupStorageConfig()
	if err != nil || storage.PathStyle || storage.Bucket != "" {
		t.Fatal(storage, err)
	}
}

func TestRuntimeFlagsRegisteredByPanel(t *testing.T) {
	args := make([]string, 0, 1+len(runtimeSettingCases))
	args = append(args, "--version")

	for _, item := range runtimeSettingCases {
		args = append(args, "--"+item.setting.FlagName+"="+item.flag)
	}

	if err := Run(t.Context(), args); err != nil {
		t.Fatal(err)
	}
}
