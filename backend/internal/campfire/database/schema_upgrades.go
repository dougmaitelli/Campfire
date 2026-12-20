package database

import "gorm.io/gorm"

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
