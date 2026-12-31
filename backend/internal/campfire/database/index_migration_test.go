package database_test

import (
	"errors"
	"strings"
	"testing"

	"campfire/internal/campfire/database"

	"gorm.io/gorm"
)

// Include database-managed indexes as well: none may disappear or change.
func indexCatalog(t *testing.T, db *database.Database) map[string]string {
	t.Helper()

	query := `SELECT name, coalesce(sql, tbl_name) AS definition FROM sqlite_master WHERE type = 'index'`
	if db.ORM().Name() == "postgres" {
		query = `SELECT indexname AS name, indexdef AS definition FROM pg_indexes WHERE schemaname = current_schema()`
	}

	var rows []struct{ Name, Definition string }
	if err := db.ORM().Raw(query).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}

	// SQLite stores the original quoting and whitespace, unlike PostgreSQL.
	normalize := strings.NewReplacer("`", "", " ", "")
	result := make(map[string]string, len(rows))

	for _, row := range rows {
		result[row.Name] = normalize.Replace(row.Definition)
	}

	return result
}

func checkIndexCatalog(t *testing.T, db *database.Database, expected map[string]string) {
	t.Helper()

	actual := indexCatalog(t, db)
	for name, definition := range expected {
		if actual[name] != definition {
			t.Errorf("index %s: got %q, want %q", name, actual[name], definition)
		}

		delete(actual, name)
	}

	for name, definition := range actual {
		t.Errorf("unexpected index %s: %s", name, definition)
	}
}

func TestIndexMigrationMatchesFreshSchema(t *testing.T) {
	source, db := migrationFixture(t)
	fresh := indexCatalog(t, db)

	// Use the released definitions, not the current tags or the rename list.
	for _, index := range []struct{ current, legacy string }{
		{"uidx_api_tokens_hash", "CREATE UNIQUE INDEX idx_api_tokens_hash ON api_tokens(hash)"},
		{"uidx_backups_server_name", "CREATE UNIQUE INDEX idx_backups_server_name ON backups(server_id,name)"},
		{"idx_console_histories_server_id", "CREATE INDEX server_console_history ON console_histories(server_id,id)"},
		{"uidx_console_snippets_server_name", "CREATE UNIQUE INDEX server_snippet_name ON console_snippets(server_id,name)"},
		{"uidx_game_events_server_event", "CREATE UNIQUE INDEX game_event_identity ON game_events(server_id,event_id)"},
		{"idx_game_events_server_receipt", "CREATE INDEX game_event_receipt ON game_events(server_id,id)"},
		{"idx_game_events_server_time", "CREATE INDEX game_event_time ON game_events(server_id,occurred_at)"},
		{"idx_game_events_server_type", "CREATE INDEX game_event_type ON game_events(server_id,type,id)"},
		{"uidx_game_media_event_attachment", "CREATE UNIQUE INDEX game_media_identity ON game_media(game_event_id,attachment_id)"},
		{"idx_integration_messages_category_due", "CREATE INDEX integration_message_category_due ON integration_messages(category,next_attempt_at)"},
		{"idx_integration_messages_due", "CREATE INDEX integration_message_due ON integration_messages(state,next_attempt_at)"},
		{"uidx_integration_messages_binding_event", "CREATE UNIQUE INDEX integration_message_event ON integration_messages(binding_id,event_id)"},
		{"idx_integration_messages_retention", "CREATE INDEX integration_message_retention ON integration_messages(binding_id,created_at,id)"},
		{"idx_log_alert_issues_server", "CREATE INDEX log_alert_server ON log_alert_issues(server_id,dismissed_at,archived)"},
		{"idx_monitoring_alerts_target", "CREATE INDEX monitoring_alert_target ON monitoring_alerts(target_type,target_id)"},
		{"idx_notification_deliveries_due", "CREATE INDEX notification_delivery_due ON notification_deliveries(state,next_attempt_at)"},
		{"idx_notification_recipients_user_unread", "CREATE INDEX notification_user_unread ON notification_recipients(user_id,read_at)"},
		{"idx_notifications_expiry", "CREATE INDEX notification_expiry ON notifications(created_at)"},
		{"idx_notifications_plugin_time", "CREATE INDEX notification_plugin_time ON notifications(plugin_id,created_at) WHERE kind = 'plugin'"},
		{"idx_notifications_target", "CREATE INDEX notification_target ON notifications(target_type,target_id)"},
		{"idx_plugin_manual_receipts_rate", "CREATE INDEX plugin_manual_rate ON plugin_manual_receipts(plugin_id,user_id,accepted_at)"},
		{"idx_plugin_runs_due", "CREATE INDEX plugin_due ON plugin_runs(state,next_attempt_at)"},
		{"uidx_plugin_runs_event", "CREATE UNIQUE INDEX plugin_event ON plugin_runs(plugin_id,server_id,event_id)"},
		{"idx_plugin_runs_history", "CREATE INDEX plugin_history ON plugin_runs(plugin_id,id)"},
		{"idx_plugin_runs_queue", "CREATE INDEX plugin_queue ON plugin_runs(plugin_id,state)"},
		{"idx_plugin_values_storage", "CREATE INDEX plugin_storage ON plugin_values(plugin_id,key,size)"},
		{"idx_plugin_webhook_receipts_rate", "CREATE INDEX plugin_webhook_rate ON plugin_webhook_receipts(plugin_id,accepted_at)"},
		{"uidx_push_jobs_recipient", "CREATE UNIQUE INDEX push_recipient ON push_jobs(notification_id,subscription_id)"},
		{"uidx_push_subscriptions_endpoint_digest", "CREATE UNIQUE INDEX idx_push_subscriptions_endpoint_digest ON push_subscriptions(endpoint_digest)"},
		{"uidx_roles_name_scope", "CREATE UNIQUE INDEX roles_name_scope ON roles(lower(name),scope)"},
		{"uidx_schedules_initial_server_id", "CREATE UNIQUE INDEX idx_schedules_initial_server_id ON schedules(initial_server_id)"},
		{"uidx_server_access_grants_server_role", "CREATE UNIQUE INDEX server_access_role ON server_access_grants(server_id,role_id)"},
		{"uidx_server_access_grants_server_user", "CREATE UNIQUE INDEX server_access_user ON server_access_grants(server_id,user_id)"},
		{"idx_server_crashes_server_time", "CREATE INDEX server_crash_time ON server_crashes(server_id,exited_at)"},
		{"uidx_server_integrations_status_page_id", "CREATE UNIQUE INDEX idx_server_integrations_status_page_id ON server_integrations(status_page_id)"},
		{"uidx_server_integrations_binding", "CREATE UNIQUE INDEX server_integration_binding ON server_integrations(integration_id,server_id,destination_id)"},
		{"idx_server_jobs_history", "CREATE INDEX server_jobs_history ON server_jobs(created_at,id)"},
		{"uidx_servers_name", "CREATE UNIQUE INDEX servers_name ON servers(lower(name))"},
		{"uidx_spark_access_grants_spark_role", "CREATE UNIQUE INDEX spark_access_role ON spark_access_grants(spark_id,role_id)"},
		{"uidx_spark_access_grants_spark_user", "CREATE UNIQUE INDEX spark_access_user ON spark_access_grants(spark_id,user_id)"},
		{"uidx_sparks_enrollment_token_hash", "CREATE UNIQUE INDEX idx_sparks_enrollment_token_hash ON sparks(enrollment_token_hash)"},
		{"uidx_sparks_name", "CREATE UNIQUE INDEX sparks_name ON sparks(lower(name))"},
		{"uidx_status_page_entries_page_server", "CREATE UNIQUE INDEX status_page_server ON status_page_entries(page_id,server_id)"},
		{"uidx_status_pages_slug", "CREATE UNIQUE INDEX idx_status_pages_slug ON status_pages(slug)"},
		{"uidx_user_identities_user_provider", "CREATE UNIQUE INDEX identity_user_provider ON user_identities(user_id,provider)"},
		{"uidx_user_ssh_keys_user_fingerprint", "CREATE UNIQUE INDEX user_ssh_fingerprint ON user_ssh_keys(user_id,fingerprint)"},
		{"uidx_users_oidc_link_email", "CREATE UNIQUE INDEX users_oidc_link_email ON users(oidc_link_email)"},
		{"uidx_users_username", "CREATE UNIQUE INDEX users_username ON users(lower(username))"},
	} {
		if err := db.ORM().Exec("DROP INDEX " + index.current).Error; err != nil {
			t.Fatal(index.current, err)
		}

		if err := db.ORM().Exec(index.legacy).Error; err != nil {
			t.Fatal(index.legacy, err)
		}
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 36").Error; err != nil {
		t.Fatal(err)
	}

	user := database.User{Username: "Original", RoleID: database.AdminRole}
	if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		upgraded, err := database.Open(t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}

		checkIndexCatalog(t, upgraded, fresh)

		duplicate := database.User{Username: "original", RoleID: database.AdminRole}
		if err := upgraded.ORM().Omit("Role").Create(&duplicate).Error; !errors.Is(err, gorm.ErrDuplicatedKey) {
			t.Fatal("case-insensitive username uniqueness lost", err)
		}

		if err := upgraded.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIndexMigrationRemovesOnlySupersededIndexes(t *testing.T) {
	source, db := migrationFixture(t)
	if err := db.ORM().Exec("CREATE INDEX local_user_lookup ON users(email)").Error; err != nil {
		t.Fatal(err)
	}

	m := db.ORM().Migrator()

	if err := m.RenameIndex(&database.User{}, "uidx_users_username", "users_username"); err != nil {
		t.Fatal(err)
	}

	// The same expression in hand-written SQL and in the GORM-created index.
	if err := db.ORM().Exec(`CREATE UNIQUE INDEX uidx_users_username ON "users" ( lower( username ) )`).Error; err != nil {
		t.Fatal(err)
	}

	expected := indexCatalog(t, db)
	delete(expected, "users_username")

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 36").Error; err != nil {
		t.Fatal(err)
	}

	upgraded, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()

	checkIndexCatalog(t, upgraded, expected)
}

func TestIndexMigrationRollsBackOnNameCollision(t *testing.T) {
	source, db := migrationFixture(t)
	for _, query := range []string{
		"DROP INDEX uidx_api_tokens_hash",
		"CREATE UNIQUE INDEX idx_api_tokens_hash ON api_tokens(hash)",
		"DROP INDEX uidx_users_username",
		"CREATE UNIQUE INDEX users_username ON users(lower(username))",
		"CREATE INDEX uidx_users_username ON users(email)",
		"UPDATE schema_migrations SET version = 36",
	} {
		if err := db.ORM().Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}

	checkIndexMigrationRejected(t, source, db, "uidx_users_username")
}

func TestIndexMigrationRejectsMalformedIdentityIndex(t *testing.T) {
	for _, test := range []struct{ name, ddl string }{
		{"not unique", "CREATE INDEX uidx_user_identities_user_provider ON user_identities(user_id,provider)"},
		{"wrong keys", "CREATE UNIQUE INDEX uidx_user_identities_user_provider ON user_identities(subject)"},
		{"reversed", "CREATE UNIQUE INDEX uidx_user_identities_user_provider ON user_identities(provider,user_id)"},
		{"partial", "CREATE UNIQUE INDEX uidx_user_identities_user_provider ON user_identities(user_id,provider) WHERE user_id > 0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source, db := migrationFixture(t)
			for _, query := range []string{
				"DROP INDEX uidx_user_identities_user_provider",
				test.ddl,
				"UPDATE schema_migrations SET version = 36",
			} {
				if err := db.ORM().Exec(query).Error; err != nil {
					t.Fatal(err)
				}
			}

			checkIndexMigrationRejected(t, source, db, "uidx_user_identities_user_provider")
		})
	}
}

func TestIndexMigrationRejectsChangedPredicate(t *testing.T) {
	source, db := migrationFixture(t)
	for _, query := range []string{
		"CREATE INDEX notification_plugin_time ON notifications(plugin_id,created_at) WHERE kind = 'plu gin'",
		"UPDATE schema_migrations SET version = 36",
	} {
		if err := db.ORM().Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}

	checkIndexMigrationRejected(t, source, db, "idx_notifications_plugin_time")
}

func TestIndexMigrationChecksPostgresConstraintDestinations(t *testing.T) {
	source, db := migrationFixture(t)
	if db.ORM().Name() != "postgres" {
		t.Skip("named constraint indexes are specific to PostgreSQL")
	}

	for _, query := range []string{
		"DROP INDEX uidx_user_identities_user_provider",
		"ALTER TABLE user_identities ADD CONSTRAINT uidx_user_identities_user_provider UNIQUE (subject)",
		"UPDATE schema_migrations SET version = 36",
	} {
		if err := db.ORM().Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}

	checkIndexMigrationRejected(t, source, db, "uidx_user_identities_user_provider")

	// Even a matching constraint cannot replace a managed index.
	for _, query := range []string{
		"ALTER TABLE user_identities DROP CONSTRAINT uidx_user_identities_user_provider",
		"ALTER TABLE user_identities ADD CONSTRAINT uidx_user_identities_user_provider UNIQUE (user_id,provider)",
		"CREATE UNIQUE INDEX identity_user_provider ON user_identities(user_id,provider)",
	} {
		if err := db.ORM().Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}

	checkIndexMigrationRejected(t, source, db, "uidx_user_identities_user_provider")
}

func TestIndexMigrationPreservesPostgresIncludeColumns(t *testing.T) {
	source, db := migrationFixture(t)
	if db.ORM().Name() != "postgres" {
		t.Skip("covering indexes with INCLUDE are specific to PostgreSQL")
	}

	for _, query := range []string{
		"DROP INDEX uidx_backups_server_name",
		"CREATE UNIQUE INDEX idx_backups_server_name ON backups(server_id,name) INCLUDE (id)",
		"UPDATE schema_migrations SET version = 36",
	} {
		if err := db.ORM().Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}

	expected := indexCatalog(t, db)
	expected["uidx_backups_server_name"] = strings.Replace(expected["idx_backups_server_name"], "idx_backups_server_name", "uidx_backups_server_name", 1)
	delete(expected, "idx_backups_server_name")

	upgraded, err := database.Open(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()

	checkIndexCatalog(t, upgraded, expected)
}

func TestIndexMigrationRejectsInvalidPostgresReplacement(t *testing.T) {
	source, db := migrationFixture(t)
	if db.ORM().Name() != "postgres" {
		t.Skip("concurrent index creation is specific to PostgreSQL")
	}

	if err := db.ORM().Exec("DROP INDEX uidx_users_username").Error; err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"Original", "original"} {
		user := database.User{Username: name, RoleID: database.AdminRole}
		if err := db.ORM().Omit("Role").Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}

	// A failed concurrent build leaves an invalid index with identical DDL.
	if err := db.ORM().Exec("CREATE UNIQUE INDEX CONCURRENTLY uidx_users_username ON users(lower(username))").Error; !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatal("expected a failed concurrent build", err)
	}

	for _, query := range []string{
		"DELETE FROM users WHERE username = 'original'",
		"CREATE UNIQUE INDEX users_username ON users(lower(username))",
		"UPDATE schema_migrations SET version = 36",
	} {
		if err := db.ORM().Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}

	checkIndexMigrationRejected(t, source, db, "uidx_users_username")
}

func checkIndexMigrationRejected(t *testing.T, source string, db *database.Database, name string) {
	t.Helper()

	before := indexCatalog(t, db)

	reopened, err := database.Open(t.Context(), source)
	if err == nil {
		_ = reopened.Close()

		t.Fatal("migration accepted conflicting index", name)
	}

	if !strings.Contains(err.Error(), name) {
		t.Fatal(err)
	}

	checkIndexCatalog(t, db, before)

	var version int
	if err := db.ORM().Table("schema_migrations").Select("version").Scan(&version).Error; err != nil || version != 36 {
		t.Fatal("migration version was not rolled back", version, err)
	}
}
