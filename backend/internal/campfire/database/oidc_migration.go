package database

import (
	"fmt"

	"gorm.io/gorm"
)

func ensureOIDCLinkEmail(tx *gorm.DB, from int) error {
	// Schema 11 did not record who set a profile email. Only a fresh admin
	// assignment can authorize automatic linking, including on development databases.
	if !tx.Migrator().HasColumn(&User{}, "OIDCLinkEmail") {
		if from == 12 {
			// These two tables only existed in the unreleased email-recovery build.
			if err := tx.Migrator().DropTable("email_tokens", "verified_emails"); err != nil {
				return err
			}
		}

		if err := tx.Migrator().AddColumn(&User{}, "OIDCLinkEmail"); err != nil {
			return err
		}
	}

	if !tx.Migrator().HasIndex(&User{}, "uidx_users_oidc_link_email") {
		if err := tx.Migrator().CreateIndex(&User{}, "uidx_users_oidc_link_email"); err != nil {
			return err
		}
	}

	return nil
}

func migrateUserIdentities(tx *gorm.DB) error {
	if !tx.Migrator().HasTable("oidc_identities") {
		return nil // The baseline check still requires user_identities.
	}

	// Previously a change of issuer started a separate subject namespace.
	// Never grant one authority access to another's accounts by merging them.
	var issuers []string
	if err := tx.Table("oidc_identities").Distinct("issuer").Limit(2).Pluck("issuer", &issuers).Error; err != nil {
		return err
	}

	if len(issuers) > 1 {
		return fmt.Errorf("multiple OIDC issuers in oidc_identities; resolve the links as described in docs/operations.md before restarting")
	}

	var duplicates []int64
	if err := tx.Table("oidc_identities").Group("user_id").Having("COUNT(*) > 1").Limit(1).Pluck("user_id", &duplicates).Error; err != nil {
		return err
	}

	if len(duplicates) != 0 {
		return fmt.Errorf("user %d has multiple OIDC subjects; resolve the duplicate links as described in docs/operations.md before restarting", duplicates[0])
	}

	if err := tx.Migrator().CreateTable(&UserIdentity{}); err != nil {
		return err
	}

	if err := tx.Exec(`INSERT INTO user_identities (provider, subject, user_id, created_at)
		SELECT ?, subject, user_id, 0 FROM oidc_identities`, OIDCProvider).Error; err != nil {
		return err
	}

	if len(issuers) == 1 {
		for _, model := range []any{&UserSession{}, &PushSubscription{}} {
			if err := tx.Model(model).Where("provider = ? AND provider <> ''", issuers[0]).Update("provider", OIDCProvider).Error; err != nil {
				return err
			}
		}
	}

	return tx.Exec("DROP TABLE oidc_identities").Error
}

func reconcileOIDCLinks(tx *gorm.DB, from int) error {
	if from > 12 {
		return nil
	}

	// Older linked profiles tracked which claims appeared on the last login.
	linkedUsers := tx.Model(&UserIdentity{}).Select("user_id").Where("provider = ?", OIDCProvider)

	return tx.Model(&User{}).Where("id IN (?) AND (oidc_name_managed = ? OR oidc_email_managed = ?)", linkedUsers, false, false).
		Updates(map[string]any{"oidc_name_managed": true, "oidc_email_managed": true}).Error
}
