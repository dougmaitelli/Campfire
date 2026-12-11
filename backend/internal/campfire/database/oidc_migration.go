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

	if !tx.Migrator().HasIndex(&User{}, "users_oidc_link_email") {
		if err := tx.Migrator().CreateIndex(&User{}, "users_oidc_link_email"); err != nil {
			return err
		}
	}

	return nil
}

func reconcileOIDCLinks(tx *gorm.DB, from int) error {
	// Older linked profiles tracked which claims appeared on the last login.
	// Reconcile existing links, including installations already on schema 12.
	if from <= 12 {
		linkedUsers := tx.Model(&OIDCIdentity{}).Select("user_id")
		if err := tx.Model(&User{}).Where("id IN (?) AND (oidc_name_managed = ? OR oidc_email_managed = ?)", linkedUsers, false, false).
			Updates(map[string]any{"oidc_name_managed": true, "oidc_email_managed": true}).Error; err != nil {
			return err
		}
	}

	if !tx.Migrator().HasIndex(&OIDCIdentity{}, "oidc_user_issuer") {
		var duplicates []OIDCIdentity
		if err := tx.Model(&OIDCIdentity{}).Select("issuer, user_id").Group("issuer, user_id").
			Having("COUNT(*) > 1").Limit(1).Scan(&duplicates).Error; err != nil {
			return err
		}

		if len(duplicates) != 0 {
			return fmt.Errorf("user %d has multiple OIDC subjects for issuer %q; resolve the duplicate links as described in docs/operations.md before restarting", duplicates[0].UserID, duplicates[0].Issuer)
		}

		if err := tx.Migrator().CreateIndex(&OIDCIdentity{}, "oidc_user_issuer"); err != nil {
			return err
		}
	}

	return nil
}
