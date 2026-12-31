package database

import (
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

type storedIndex struct {
	TableName       string
	Name            string
	Definition      string
	IsUnique        bool
	Invalid         bool
	Keys            string
	Partial         bool
	ConstraintOwned bool
}

// PostgreSQL constraints can occupy a destination name. Check their keys,
// but never rename their indexes or use them to replace a managed index.
func applicationIndexes(tx *gorm.DB) (map[string]storedIndex, error) {
	query := `SELECT m.tbl_name AS table_name, m.name, m.sql AS definition,
			i."unique" AS is_unique, i.partial,
			(SELECT group_concat(coalesce(k.name, '?'), ',' ORDER BY k.seqno)
			 FROM pragma_index_xinfo(m.name) k WHERE k.key) AS keys
		FROM sqlite_master m JOIN pragma_index_list(m.tbl_name) i ON i.name = m.name
		WHERE m.type = 'index' AND m.sql IS NOT NULL`
	if tx.Name() == "postgres" {
		query = `SELECT t.relname AS table_name, i.relname AS name, pg_get_indexdef(i.oid) AS definition,
				x.indisunique AS is_unique, NOT (x.indisvalid AND x.indisready) AS invalid,
				x.indpred IS NOT NULL AS partial,
				array_to_string(ARRAY(SELECT pg_get_indexdef(i.oid, k, false)
					FROM generate_series(1, x.indnkeyatts) k), ',') AS keys,
				EXISTS (SELECT 1 FROM pg_constraint c
					WHERE c.conindid = i.oid AND c.contype IN ('p', 'u', 'x')) AS constraint_owned
			FROM pg_index x JOIN pg_class i ON i.oid = x.indexrelid
			JOIN pg_class t ON t.oid = x.indrelid
			JOIN pg_namespace n ON n.oid = i.relnamespace
			WHERE n.nspname = current_schema()`
	}

	var rows []storedIndex
	if err := tx.Raw(query).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("inspect database indexes: %w", err)
	}

	indexes := make(map[string]storedIndex, len(rows))
	for _, row := range rows {
		indexes[row.Name] = row
	}

	return indexes, nil
}

// Match only simple quoted identifiers and whitespace outside SQL strings.
// Keep token boundaries, expression punctuation and literal values intact.
var (
	indexTokens     = regexp.MustCompile("'(?:''|[^'])*'|\"(?:\"\"|[^\"])*\"|`(?:``|[^`])*`|\\[[^]]*\\]|\\w+|\\S")
	indexIdentifier = regexp.MustCompile(`^[a-z_][a-z_0-9]*$`)
)

func sqliteIndexDefinition(sql string) string {
	tokens := indexTokens.FindAllString(sql, -1)
	for i, token := range tokens {
		if len(token) > 2 && strings.ContainsAny(token[:1], "\"`[") && indexIdentifier.MatchString(token[1:len(token)-1]) {
			tokens[i] = token[1 : len(token)-1]
		}
	}

	return strings.Join(tokens, "\x00")
}

func checkIndex(index storedIndex, table, name string) error {
	if index.Invalid || index.TableName != table || index.IsUnique != strings.HasPrefix(name, "uidx_") {
		return fmt.Errorf("invalid index %s on %s", index.Name, table)
	}

	// These uniqueness guarantees are checked by name on every startup.
	// A namesake must not let an incomplete release baseline pass validation.
	var keys string

	switch name {
	case "uidx_user_identities_user_provider":
		keys = "user_id,provider"
	case "uidx_backups_server_name":
		keys = "server_id,name"
	case "uidx_users_oidc_link_email":
		keys = "oidc_link_email"
	}

	if keys != "" && (index.Partial || index.Keys != keys) {
		return fmt.Errorf("index %s must cover %s (%s) without a predicate", index.Name, table, keys)
	}

	return nil
}

// Only rename indexes owned by the application. Older upgrades can create
// tables and indexes directly under their new names before reaching version 37.
func migrateIndexNames(tx *gorm.DB) error {
	indexes, err := applicationIndexes(tx)
	if err != nil {
		return err
	}

	m := tx.Migrator()

	for _, index := range []struct{ table, old, name string }{
		{"api_tokens", "idx_api_tokens_hash", "uidx_api_tokens_hash"},
		{"backups", "idx_backups_server_name", "uidx_backups_server_name"},
		{"console_histories", "server_console_history", "idx_console_histories_server_id"},
		{"console_snippets", "server_snippet_name", "uidx_console_snippets_server_name"},
		{"game_events", "game_event_identity", "uidx_game_events_server_event"},
		{"game_events", "game_event_receipt", "idx_game_events_server_receipt"},
		{"game_events", "game_event_time", "idx_game_events_server_time"},
		{"game_events", "game_event_type", "idx_game_events_server_type"},
		{"game_media", "game_media_identity", "uidx_game_media_event_attachment"},
		{"integration_messages", "integration_message_category_due", "idx_integration_messages_category_due"},
		{"integration_messages", "integration_message_due", "idx_integration_messages_due"},
		{"integration_messages", "integration_message_event", "uidx_integration_messages_binding_event"},
		{"integration_messages", "integration_message_retention", "idx_integration_messages_retention"},
		{"log_alert_issues", "log_alert_server", "idx_log_alert_issues_server"},
		{"monitoring_alerts", "monitoring_alert_target", "idx_monitoring_alerts_target"},
		{"notification_deliveries", "notification_delivery_due", "idx_notification_deliveries_due"},
		{"notification_recipients", "notification_user_unread", "idx_notification_recipients_user_unread"},
		{"notifications", "notification_expiry", "idx_notifications_expiry"},
		{"notifications", "notification_plugin_time", "idx_notifications_plugin_time"},
		{"notifications", "notification_target", "idx_notifications_target"},
		{"plugin_manual_receipts", "plugin_manual_rate", "idx_plugin_manual_receipts_rate"},
		{"plugin_runs", "plugin_due", "idx_plugin_runs_due"},
		{"plugin_runs", "plugin_event", "uidx_plugin_runs_event"},
		{"plugin_runs", "plugin_history", "idx_plugin_runs_history"},
		{"plugin_runs", "plugin_queue", "idx_plugin_runs_queue"},
		{"plugin_values", "plugin_storage", "idx_plugin_values_storage"},
		{"plugin_webhook_receipts", "plugin_webhook_rate", "idx_plugin_webhook_receipts_rate"},
		{"push_jobs", "push_recipient", "uidx_push_jobs_recipient"},
		{"push_subscriptions", "idx_push_subscriptions_endpoint_digest", "uidx_push_subscriptions_endpoint_digest"},
		{"roles", "roles_name_scope", "uidx_roles_name_scope"},
		{"schedules", "idx_schedules_initial_server_id", "uidx_schedules_initial_server_id"},
		{"server_access_grants", "server_access_role", "uidx_server_access_grants_server_role"},
		{"server_access_grants", "server_access_user", "uidx_server_access_grants_server_user"},
		{"server_crashes", "server_crash_time", "idx_server_crashes_server_time"},
		{"server_integrations", "idx_server_integrations_status_page_id", "uidx_server_integrations_status_page_id"},
		{"server_integrations", "server_integration_binding", "uidx_server_integrations_binding"},
		{"server_jobs", "server_jobs_history", "idx_server_jobs_history"},
		{"servers", "servers_name", "uidx_servers_name"},
		{"spark_access_grants", "spark_access_role", "uidx_spark_access_grants_spark_role"},
		{"spark_access_grants", "spark_access_user", "uidx_spark_access_grants_spark_user"},
		{"sparks", "idx_sparks_enrollment_token_hash", "uidx_sparks_enrollment_token_hash"},
		{"sparks", "sparks_name", "uidx_sparks_name"},
		{"status_page_entries", "status_page_server", "uidx_status_page_entries_page_server"},
		{"status_pages", "idx_status_pages_slug", "uidx_status_pages_slug"},
		{"user_identities", "identity_user_provider", "uidx_user_identities_user_provider"},
		{"user_ssh_keys", "user_ssh_fingerprint", "uidx_user_ssh_keys_user_fingerprint"},
		{"users", "users_oidc_link_email", "uidx_users_oidc_link_email"},
		{"users", "users_username", "uidx_users_username"},
	} {
		current, exists := indexes[index.name]
		if exists {
			if err := checkIndex(current, index.table, index.name); err != nil {
				return err
			}
		}

		legacy, ok := indexes[index.old]
		if !ok || legacy.ConstraintOwned || legacy.TableName != index.table {
			continue
		}

		if err := checkIndex(legacy, index.table, index.name); err != nil {
			return err
		}

		if exists {
			// Never discard a uniqueness guarantee on a name collision.
			before := strings.Replace(legacy.Definition, index.old, index.name, 1)
			after := current.Definition

			if tx.Name() == "sqlite" {
				before, after = sqliteIndexDefinition(before), sqliteIndexDefinition(after)
			}

			if current.ConstraintOwned || before != after {
				return fmt.Errorf("cannot rename index %s: conflicting definition for %s", index.old, index.name)
			}

			if err := m.DropIndex(index.table, index.old); err != nil {
				return fmt.Errorf("remove superseded index %s: %w", index.old, err)
			}

			continue
		}

		// PostgreSQL renames in place. SQLite's migrator replays the stored
		// CREATE INDEX statement with just the name replaced, inside this tx.
		if err := m.RenameIndex(index.table, index.old, index.name); err != nil {
			return fmt.Errorf("rename index %s to %s: %w", index.old, index.name, err)
		}
	}

	return nil
}
