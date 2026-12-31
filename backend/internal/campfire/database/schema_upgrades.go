package database

import (
	"errors"
	"time"

	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/integrations"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
)

// Indexed by destination version. Markers 1 and 2 can describe the same
// physical schema. The early backup and deletion upgrades require a validated
// baseline; schema 12 also shipped in more than one form (see upgradeSchema).
var schemaUpgrades = [...]func(*gorm.DB) error{
	5: func(tx *gorm.DB) error { return ensureTables(tx, &ServerCrash{}) },
	6: func(tx *gorm.DB) error { return ensureTables(tx, &StatusPage{}, &StatusPageEntry{}) },
	7: migrateGameAddresses,
	8: func(tx *gorm.DB) error {
		for _, row := range []any{&ServerResourceBucket{}, &SparkResourceBucket{}} {
			if err := ensureColumns(tx, row, "OnlineSeconds", "OfflineSeconds"); err != nil {
				return err
			}
		}

		return nil
	},
	9:  func(tx *gorm.DB) error { return ensureColumns(tx, &UserSession{}, "CreatedAt", "UserAgent") },
	10: func(tx *gorm.DB) error { return ensureTables(tx, &UserMFA{}) },
	11: migrateMFADevices,
	13: migrateStatusPageBindings,
	14: migrateScheduleBackupPresets,
	15: func(tx *gorm.DB) error {
		if err := ensureColumns(tx, &User{}, "Language"); err != nil {
			return err
		}

		return ensureColumns(tx, &Notification{}, "Message")
	},
	16: func(tx *gorm.DB) error { return ensureColumns(tx, &APIToken{}, "AllowedIPs") },
	17: func(tx *gorm.DB) error { return ensureTables(tx, &UserSSHKey{}) },
	18: func(tx *gorm.DB) error { return ensureColumns(tx, &Server{}, "RestartPolicy") },
	19: func(tx *gorm.DB) error { return ensureTables(tx, &ConsoleSnippet{}, &ConsoleHistory{}) },
	20: func(tx *gorm.DB) error { return ensureColumns(tx, &Server{}, "RetainedReservation") },
	21: func(tx *gorm.DB) error { return ensureTables(tx, &PushSubscription{}, &PushJob{}) },
	22: func(tx *gorm.DB) error { return ensureColumns(tx, &UserSession{}, "StaySignedIn") },
	23: func(tx *gorm.DB) error {
		return ensureTables(tx, &Plugin{}, &PluginGrant{}, &PluginRun{}, &PluginValue{})
	},
	24: func(tx *gorm.DB) error { return ensureTables(tx, &PluginSecretCleanup{}) },
	25: migratePluginActions,
	26: migrateScheduleRevisions,
	27: migrateDeliveryOutcomes,
	28: func(tx *gorm.DB) error {
		if err := ensureColumns(tx, &Notification{}, "PluginID"); err != nil {
			return err
		}

		if tx.Migrator().HasIndex(&Notification{}, "idx_notifications_plugin_time") {
			return nil
		}

		return tx.Migrator().CreateIndex(&Notification{}, "idx_notifications_plugin_time")
	},
	29: migrateNotificationHistory,
	30: migratePluginWebhooks,
	31: func(tx *gorm.DB) error {
		return tx.FirstOrCreate(&RolePermission{RoleID: OwnerRole, Permission: accessperm.ServerPluginsRun}).Error
	},
	32: func(tx *gorm.DB) error {
		if err := ensureTables(tx, &PluginManualReceipt{}); err != nil {
			return err
		}

		return ensureColumns(tx, &PluginRun{}, "Delegated")
	},
	33: func(tx *gorm.DB) error {
		return ensureColumns(tx, &Plugin{}, "UpdateCheckedAt", "UpdateAvailable", "UpdateVersion", "UpdateDigest", "UpdateError", "UpdateAutomatic")
	},
	34: func(tx *gorm.DB) error { return ensureTables(tx, &PanelRelease{}) },
	35: migrateUserIdentities,
	36: migrateCPUAllocationHistory,
	37: migrateIndexNames,
	38: migrateEmberURLs,
	39: migrateAuditActions,
}

const schemaVersion = len(schemaUpgrades) - 1

func upgradeSchema(tx *gorm.DB, from int) error {
	for _, upgrade := range schemaUpgrades[from+1:] {
		if upgrade != nil {
			if err := upgrade(tx); err != nil {
				return err
			}
		}
	}

	// These columns and indexes varied within a marker, so check the physical
	// schema even when opening a database already at the current version.
	if err := ensureOIDCLinkEmail(tx, from); err != nil {
		return err
	}

	if err := ensureColumns(tx, &ServerIntegration{}, "DeletedPageTitle"); err != nil {
		return err
	}

	legacy := from <= 2 && !tx.Migrator().HasColumn(&Backup{}, "id")
	if err := validateBaseline(tx, legacy, from < 4); err != nil {
		return err
	}

	if from < 4 {
		if err := ensureColumns(tx, &Server{}, "DeletionPending"); err != nil {
			return err
		}
	}

	if legacy {
		if err := migrateIndependentBackups(tx); err != nil {
			return err
		}
	}

	if err := validateBackupIdentity(tx); err != nil {
		return err
	}

	if !tx.Migrator().HasIndex(&UserIdentity{}, "uidx_user_identities_user_provider") {
		return errors.New("user_identities is missing its user/provider uniqueness index (uidx_user_identities_user_provider)")
	}

	return reconcileOIDCLinks(tx, from)
}

func ensureTables(tx *gorm.DB, rows ...any) error {
	for _, row := range rows {
		if !tx.Migrator().HasTable(row) {
			if err := tx.Migrator().CreateTable(row); err != nil {
				return err
			}
		}
	}

	return nil
}

func ensureColumns(tx *gorm.DB, row any, fields ...string) error {
	for _, field := range fields {
		if !tx.Migrator().HasColumn(row, field) {
			if err := tx.Migrator().AddColumn(row, field); err != nil {
				return err
			}
		}
	}

	return nil
}

func migrateAuditActions(tx *gorm.DB) error {
	// Only these first-party identifiers changed. Hyphens in other actions
	// and in targets such as status-page:<id> are significant.
	return tx.Model(&AuditEvent{}).Where("action IN ?", []string{
		"ember.check-update", "ember.preview-url",
		"notification.retry-deliveries",
		"plugin.check-update", "plugin.download-update",
		"server.log-alert.dismiss", "spark.force-update",
		"ssh-key.add", "ssh-key.revoke",
		"status-page.create", "status-page.delete", "status-page.update",
		"status-page.discord.preview", "status-page.discord.retry",
	}).UpdateColumn("action", gorm.Expr("REPLACE(action, '-', '_')")).Error
}

func migrateCPUAllocationHistory(tx *gorm.DB) error {
	for _, row := range []any{&ServerResourceBucket{}, &SparkResourceBucket{}} {
		if err := ensureColumns(tx, row, "CPUAllocationCount", "CPUAllocationSum"); err != nil {
			return err
		}

		// Legacy buckets kept only the mean limit, not its pairing with each
		// reading. Approximate within each five-minute bucket before regrouping;
		// any unlimited sample makes that bucket's denominator unknowable.
		if err := tx.Model(row).
			Where("cpu_allocation_count = 0 AND cpu_count > 0 AND sample_count > 0 AND cpu_unlimited = 0 AND cpu_limit_sum > 0").
			Updates(map[string]any{
				"cpu_allocation_count": gorm.Expr("cpu_count"),
				"cpu_allocation_sum":   gorm.Expr("cpu_sum * sample_count / cpu_limit_sum"),
			}).Error; err != nil {
			return err
		}
	}

	return nil
}

func migratePluginWebhooks(tx *gorm.DB) error {
	if err := ensureColumns(tx, &AuditEvent{}, "PluginID", "OperationID"); err != nil {
		return err
	}

	if err := ensureTables(tx, &PluginWebhookReceipt{}); err != nil {
		return err
	}

	if err := ensureColumns(tx, &Plugin{}, "ApprovedBy"); err != nil {
		return err
	}

	if err := ensureColumns(tx, &PluginRun{}, "ServerAction", "ServerActionOutcome", "OperationID"); err != nil {
		return err
	}

	if err := ensureColumns(tx, &PluginGrant{}, "OperationToken"); err != nil {
		return err
	}

	return ensureColumns(tx, &ScheduleRun{}, "PluginOperationToken")
}

func migrateNotificationHistory(tx *gorm.DB) error {
	if err := ensureColumns(tx, &PluginRun{}, "NoticeOutcome"); err != nil {
		return err
	}

	if err := ensureColumns(tx, &Notification{}, "PluginTitle"); err != nil {
		return err
	}

	if tx.Migrator().HasIndex(&Notification{}, "idx_notifications_expiry") {
		return nil
	}

	return tx.Migrator().CreateIndex(&Notification{}, "idx_notifications_expiry")
}

func migrateMFADevices(tx *gorm.DB) error {
	if err := ensureColumns(tx, &UserMFA{}, "Devices", "PendingName"); err != nil {
		return err
	}

	var factors []UserMFA
	if err := tx.Find(&factors).Error; err != nil {
		return err
	}

	for _, factor := range factors {
		if factor.SecretRef != "" && len(factor.Devices) == 0 {
			factor.Devices = []MFADevice{{ID: "legacy", Name: "Authenticator", SecretRef: factor.SecretRef, LastCounter: factor.LastCounter}}
			if err := tx.Omit("User").Save(&factor).Error; err != nil {
				return err
			}
		}
	}

	return nil
}

func migrateStatusPageBindings(tx *gorm.DB) error {
	if tx.Migrator().HasColumn(&ServerIntegration{}, "StatusPageID") {
		return nil
	}

	if err := tx.Exec("ALTER TABLE server_integrations ALTER COLUMN server_id DROP NOT NULL").Error; err != nil {
		return err
	}

	if err := tx.Migrator().AddColumn(&ServerIntegration{}, "StatusPageID"); err != nil {
		return err
	}

	return tx.Migrator().CreateIndex(&ServerIntegration{}, "StatusPageID")
}

func migratePluginActions(tx *gorm.DB) error {
	if err := ensureColumns(tx, &Schedule{}, "PluginID", "PluginAction", "PluginDigest", "PluginManual"); err != nil {
		return err
	}

	if err := ensureColumns(tx, &ScheduleRun{}, "PluginID", "PluginAction", "PluginDigest"); err != nil {
		return err
	}

	return ensureColumns(tx, &PluginRun{}, "ActionUserID", "ScheduleRunID")
}

func migrateScheduleRevisions(tx *gorm.DB) error {
	if err := ensureColumns(tx, &Schedule{}, "Revision"); err != nil {
		return err
	}

	// The leading schedule ID still covers history lookups. Including state
	// lets due polling check for active attempts without scanning past runs.
	m := tx.Migrator()
	if !m.HasIndex(&ScheduleRun{}, "idx_schedule_runs_schedule_state") {
		if err := m.CreateIndex(&ScheduleRun{}, "idx_schedule_runs_schedule_state"); err != nil {
			return err
		}
	}

	if m.HasIndex(&ScheduleRun{}, "idx_schedule_runs_schedule_id") {
		return m.DropIndex(&ScheduleRun{}, "idx_schedule_runs_schedule_id")
	}

	return nil
}

// Before the storage fence, a committed write could leave a run running,
// waiting for backoff or available for manual retry. Only the exact package
// digest can prove that the guest had no storage permission.
func retireLegacyPluginRuns(tx *gorm.DB) error {
	var installed []Plugin
	if err := tx.Select("digest", "manifest", "previous_digest", "previous_manifest").Find(&installed).Error; err != nil {
		return err
	}

	var withoutStorage []string

	for _, item := range installed {
		if !item.Manifest.Allows(plugins.PermissionStorage) {
			withoutStorage = append(withoutStorage, item.Digest)
		}

		if item.PreviousDigest != "" && !item.PreviousManifest.Allows(plugins.PermissionStorage) {
			withoutStorage = append(withoutStorage, item.PreviousDigest)
		}
	}

	// Manual retries reset attempts but retain the last attempt's revision.
	unsafe := tx.Where("state IN ? OR (state = ? AND (attempts > 0 OR revision <> ''))",
		[]plugins.RunState{plugins.RunRunning, plugins.RunFailed}, plugins.RunPending)
	if len(withoutStorage) != 0 {
		unsafe = unsafe.Where("digest NOT IN ?", withoutStorage)
	}

	if err := tx.Model(&PluginRun{}).Where("state = ?", "uncertain").Or(unsafe).Updates(map[string]any{
		"state": plugins.RunFailed, "error": plugins.RequestFailed, "payload": nil, "lease": "", "next_attempt_at": 0,
	}).Error; err != nil {
		return err
	}

	// A manually retried run may already have a terminal schedule outcome.
	retired := tx.Model(&PluginRun{}).Select("schedule_run_id").Where("error = ? AND schedule_run_id <> ''", plugins.RequestFailed)

	return tx.Model(&ScheduleRun{}).Where("action = ? AND state = ? AND id IN (?)", ScheduleActionPlugin, execution.Running, retired).
		Updates(map[string]any{"state": execution.Failed, "message": plugins.RequestFailed, "finished_at": time.Now().Unix(), "content": ""}).Error
}

func migrateDeliveryOutcomes(tx *gorm.DB) error {
	const oldError = "plugin.delivery_uncertain"

	if err := retireLegacyPluginRuns(tx); err != nil {
		return err
	}

	if err := tx.Model(&Plugin{}).Where("error = ?", oldError).Update("error", plugins.RequestFailed).Error; err != nil {
		return err
	}

	// Schedule history can outlive both the run and its installation.
	if err := tx.Model(&ScheduleRun{}).Where("action = ? AND state = ? AND message = ?", ScheduleActionPlugin, execution.Interrupted, oldError).
		Updates(map[string]any{"state": execution.Failed, "message": plugins.RequestFailed}).Error; err != nil {
		return err
	}

	if err := upgradeIntegrationCooldowns(tx); err != nil {
		return err
	}

	// Leave active provider lookups and singleton card reconciliation alone.
	return tx.Model(&IntegrationMessage{}).
		Where("state IN ? AND next_attempt_at = 0 AND category <> ?", []string{"uncertain", "global_rate_limited_uncertain"}, integrations.CardCategory).
		Updates(map[string]any{"state": integrations.MessageUnverified, "error": integrations.UnverifiedMessage}).Error
}

func migrateScheduleBackupPresets(tx *gorm.DB) error {
	if err := ensureColumns(tx, &Schedule{}, "InitialServerID"); err != nil {
		return err
	}

	if !tx.Migrator().HasIndex(&Schedule{}, "InitialServerID") {
		if err := tx.Migrator().CreateIndex(&Schedule{}, "InitialServerID"); err != nil {
			return err
		}
	}

	return ensureColumns(tx, &BackupPolicy{}, "LocalPreset", "RemotePreset", "SavedataLocalPreset", "SavedataRemotePreset")
}
