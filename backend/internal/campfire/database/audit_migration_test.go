package database_test

import (
	"testing"

	"campfire/internal/campfire/audit"
	"campfire/internal/campfire/database"
)

func TestAuditActionMigration(t *testing.T) {
	source, db := migrationFixture(t)
	actions := []struct{ before, after audit.Action }{
		{"ember.check-update", "ember.check_update"},
		{"ember.preview-url", "ember.preview_url"},
		{"notification.retry-deliveries", "notification.retry_deliveries"},
		{"plugin.check-update", "plugin.check_update"},
		{"plugin.download-update", "plugin.download_update"},
		{"server.log-alert.dismiss", "server.log_alert.dismiss"},
		{"spark.force-update", "spark.force_update"},
		{"ssh-key.add", "ssh_key.add"},
		{"ssh-key.revoke", "ssh_key.revoke"},
		{"status-page.create", "status_page.create"},
		{"status-page.delete", "status_page.delete"},
		{"status-page.discord.preview", "status_page.discord.preview"},
		{"status-page.discord.retry", "status_page.discord.retry"},
		{"status-page.update", "status_page.update"},
		{"plugin.check_update", "plugin.check_update"},
		{"plugin.check-update.extra", "plugin.check-update.extra"},
		{"plugin.my-action", "plugin.my-action"},
	}

	rows := make([]database.AuditEvent, len(actions))
	for i, action := range actions {
		rows[i] = database.AuditEvent{
			ID: string(action.before), Action: action.before, Target: "status-page:my-page",
			APITokenID: 7, Username: "saved-name", PluginID: "my-tool", OperationID: "my-operation",
			Outcome: audit.Accepted, Status: 202, CreatedAt: int64(i + 1),
		}
	}

	if err := db.ORM().Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 38").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()

	var stored []database.AuditEvent
	if err := upgraded.ORM().Order("created_at").Find(&stored).Error; err != nil || len(stored) != len(rows) {
		t.Fatal("unexpected audit history", len(stored), err)
	}

	for i, want := range rows {
		want.Action = actions[i].after
		if stored[i] != want {
			t.Errorf("audit event %s: got %+v, want %+v", want.ID, stored[i], want)
		}
	}
}
