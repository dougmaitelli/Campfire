package database

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
)

type schemaMigration struct {
	Version int `gorm:"primaryKey;autoIncrement:false"`
}

// baselineModels is the complete schema, not a sequence of development upgrades.
func baselineModels() []any {
	return []any{
		&Spark{}, &Ember{}, &Role{}, &RolePermission{}, &User{}, &UserSession{}, &UserMFA{}, &PanelRelease{},
		&OIDCIdentity{}, &Server{}, &ServerAccessGrant{}, &SparkAccessGrant{},
		&SparkIdentity{}, &Schedule{}, &ScheduleRun{}, &AuditEvent{}, &MonitoringAlert{},
		&ServerJob{}, &BackupPolicy{}, &Backup{}, &APIToken{}, &UserSSHKey{},
		&Notification{}, &NotificationRecipient{}, &NotificationDelivery{}, &AlertState{},
		&PushSubscription{}, &PushJob{},
		&ServerResourceSample{}, &SparkResourceSample{}, &ServerResourceBucket{}, &SparkResourceBucket{},
		&GameEvent{}, &GameEventFieldLabel{}, &GameIntegrationRegistration{}, &GameMedia{},
		&LogAlertIssue{}, &Integration{}, &IntegrationCooldown{}, &ServerIntegration{}, &IntegrationMessage{}, &ServerCrash{},
		&StatusPage{}, &StatusPageEntry{}, &ConsoleSnippet{}, &ConsoleHistory{},
		&Plugin{}, &PluginGrant{}, &PluginRun{}, &PluginValue{}, &PluginSecretCleanup{}, &PluginWebhookReceipt{}, &PluginManualReceipt{},
	}
}

func migrate(db *gorm.DB) error {
	return Transaction(db, func(tx *gorm.DB) error {
		if !tx.Migrator().HasTable(&schemaMigration{}) {
			return initializeSchema(tx)
		}

		var versions []int
		if err := tx.Model(&schemaMigration{}).Pluck("version", &versions).Error; err != nil {
			return fmt.Errorf("read schema version: %w", err)
		}

		if len(versions) != 1 || versions[0] < 1 || versions[0] > schemaVersion {
			return fmt.Errorf("unsupported database schema history %v; expected baseline version %d", versions, schemaVersion)
		}

		from := versions[0]
		if err := upgradeSchema(tx, from); err != nil {
			return err
		}

		if from == schemaVersion {
			return nil
		}

		return tx.Model(&schemaMigration{}).Where("version = ?", from).Update("version", schemaVersion).Error
	})
}

func initializeSchema(tx *gorm.DB) error {
	tables, err := tx.Migrator().GetTables()
	if err != nil {
		return err
	}

	if len(tables) != 0 {
		return errors.New("unversioned database is not empty; older development data is unsupported")
	}

	if err := tx.Migrator().CreateTable(&schemaMigration{}); err != nil {
		return fmt.Errorf("initialize schema version: %w", err)
	}

	if err := tx.AutoMigrate(baselineModels()...); err != nil {
		return fmt.Errorf("initialize baseline schema: %w", err)
	}

	if err := seedRoles(tx); err != nil {
		return fmt.Errorf("seed built-in roles: %w", err)
	}

	return tx.Create(&schemaMigration{Version: schemaVersion}).Error
}

func validateBaseline(tx *gorm.DB, legacyBackups, legacyDeletion bool) error {
	for _, model := range baselineModels() {
		statement := &gorm.Statement{DB: tx}
		if err := statement.Parse(model); err != nil {
			return err
		}

		if !tx.Migrator().HasTable(model) {
			return fmt.Errorf("database does not match the release baseline: missing table %s; older development data is unsupported", statement.Schema.Table)
		}

		columns, err := tx.Migrator().ColumnTypes(model)
		if err != nil {
			return fmt.Errorf("inspect baseline table %s: %w", statement.Schema.Table, err)
		}

		present := make(map[string]bool, len(columns))
		for _, column := range columns {
			present[column.Name()] = true
		}

		for _, field := range statement.Schema.Fields {
			if legacyDeletion && statement.Schema.Table == "servers" && field.DBName == "deletion_pending" {
				continue
			}

			if legacyBackups && statement.Schema.Table == "backups" && (field.DBName == "id" || field.DBName == "owner_user_id" || field.DBName == "local_store" || field.DBName == "local_key") {
				continue
			}

			if field.DBName != "" && !field.IgnoreMigration && !present[field.DBName] {
				return fmt.Errorf("database does not match the release baseline: missing column %s.%s; older development data is unsupported", statement.Schema.Table, field.DBName)
			}
		}
	}

	return nil
}
