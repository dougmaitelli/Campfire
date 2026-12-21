package cli

import (
	"testing"

	"campfire/internal/shared/settings"
)

func TestHistoryRetentionConfiguration(t *testing.T) {
	for _, values := range [][3]string{
		{"-1", "0", "0"}, {"0", "-1", "0"}, {"0", "0", "-1"},
		{"36501", "0", "0"}, {"0", "36501", "0"}, {"0", "0", "36501"},
		{"bad", "1", "0"}, {"1", "1.5", "0"}, {"0", "0", "bad"}, {"9223372036854775808", "0", "0"},
	} {
		if _, err := parseHistoryRetention(values[0], values[1], values[2]); err == nil {
			t.Fatal("invalid history retention accepted", values)
		}
	}

	config, err := parseHistoryRetention("90", "30", "7")
	if err != nil || config.AuditDays != 90 || config.OperationDays != 30 || config.NotificationDays != 7 {
		t.Fatal("independent retention values lost", config, err)
	}

	for _, days := range []string{"90", "0"} {
		config, err := parseHistoryRetention(days, days, days)
		if err != nil {
			t.Fatalf("retention %s rejected: %v", days, err)
		}

		if days == "90" && (config.AuditDays != 90 || config.OperationDays != 90 || config.NotificationDays != 90) {
			t.Fatal("90-day retention values lost", config)
		}

		if days == "0" && (config.AuditDays != 0 || config.OperationDays != 0 || config.NotificationDays != 0) {
			t.Fatal("explicit unlimited retention values lost", config)
		}
	}

	t.Setenv(settings.CampfireAuditRetentionDays.EnvironmentName, "invalid")

	if err := Run(t.Context(), []string{"--" + settings.CampfireListen.FlagName, "127.0.0.1:0"}); err == nil {
		t.Fatal("invalid environment retention accepted")
	}

	if err := Run(t.Context(), []string{"--" + settings.Version.FlagName}); err != nil {
		t.Fatal("version command validated storage settings", err)
	}
}
