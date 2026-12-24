package repository

import (
	"context"
	"strings"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
)

// Match every issuer/client namespace owned by this installation. LIKE would
// let underscores in valid plugin IDs match another installation's credentials.
const pluginProviderScope = "substr(provider, 1, length(?)) = ?"

func pluginLoginPrefix(id string) string { return "plugin:" + id + ":" }

func revokePluginLogins(tx *gorm.DB, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}

	// Scan each credential table once, including historical issuer bindings.
	predicates := make([]string, len(ids))

	args := make([]any, 0, 2*len(ids))
	for i, id := range ids {
		predicates[i] = pluginProviderScope

		prefix := pluginLoginPrefix(id)
		args = append(args, prefix, prefix)
	}

	return revokeSessionBindings(tx, strings.Join(predicates, " OR "), args...)
}

func enabledLoginPlugins(tx *gorm.DB) *gorm.DB {
	return tx.Model(&database.Plugin{}).Where("state = ?", plugins.Enabled).
		Where(jsonText(tx, pluginManifestJSON(tx), "auth_provider", "issuer") + " <> ''")
}

// Revoke member logins as part of disabling, deleting or demoting their
// approver. Restoring the administrator cannot revive an in-flight callback.
func revokeApprovedLogins(tx *gorm.DB, adminID int64) error {
	var ids []string
	if err := enabledLoginPlugins(tx).Where("approved_by = ?", adminID).Pluck("id", &ids).Error; err != nil {
		return err
	}

	return rotatePluginGenerations(tx, ids, time.Now().Unix())
}

// LoginPlugin pairs a reviewed registration with its link-only authority.
type LoginPlugin struct {
	plugins.Installation
	Authority LoginAuthority
}

// LoginPlugins reads the current provider registry without loading guest settings,
// unrelated credential references, package history, or server grants.
func (r *AuthRepository) LoginPlugins(ctx context.Context) ([]LoginPlugin, error) {
	rows, err := loginPlugins(r.db.WithContext(ctx), "")
	if err != nil {
		return nil, err
	}

	result := make([]LoginPlugin, 0, len(rows))
	for _, item := range rows {
		authority := PluginLoginAuthority(item)
		if authority.ProviderID() != "" {
			result = append(result, LoginPlugin{Installation: item, Authority: authority})
		}
	}

	return result, nil
}

// PluginLoginActive rechecks only the installation bound to this session.
func (r *AuthRepository) PluginLoginActive(ctx context.Context, provider string) (bool, error) {
	id := plugins.LoginPluginID(provider)
	if id == "" {
		return false, nil
	}

	rows, err := loginPlugins(r.db.WithContext(ctx), id)
	if err != nil {
		return false, err
	}

	return len(rows) == 1 && rows[0].LoginProviderID() == provider, nil
}

func loginPlugins(tx *gorm.DB, id string) ([]plugins.Installation, error) {
	var rows []struct {
		ID, Generation, ClientID, SecretRef string
		ApprovedBy                          int64
		Manifest                            plugins.Manifest `gorm:"serializer:json"`
	}

	columns := "id, generation, approved_by, manifest, " + jsonText(tx, "settings", plugins.AuthClientIDKey) + " AS client_id"
	if id == "" {
		columns += ", " + jsonText(tx, "secret_refs", plugins.AuthClientSecretKey) + " AS secret_ref"
	}

	query := enabledLoginPlugins(tx).Select(columns).
		Where("generation <> '' AND approved_by > 0").
		Where("EXISTS (?)", pluginAdministrators(tx).Where("users.id = plugins.approved_by")).
		Order("id")
	if id != "" {
		query = query.Where("id = ?", id)
	}

	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}

	items := make([]plugins.Installation, 0, len(rows))
	for _, row := range rows {
		item := plugins.Installation{
			Manifest: row.Manifest, Generation: row.Generation, ApprovedBy: row.ApprovedBy, State: plugins.Enabled,
			Settings: map[string]string{plugins.AuthClientIDKey: row.ClientID},
			Secrets:  map[string]string{plugins.AuthClientSecretKey: row.SecretRef},
		}
		if row.ID == item.Manifest.ID {
			items = append(items, item)
		}
	}

	return items, nil
}

// PluginLoginAuthority snapshots the approved namespace, not the installation's
// mutable settings or secrets. Plugins have no account management policy.
func PluginLoginAuthority(item plugins.Installation) LoginAuthority {
	provider := item.LoginProviderID()
	if provider == "" || item.State != plugins.Enabled || item.Generation == "" || item.ApprovedBy <= 0 {
		return LoginAuthority{}
	}

	id, generation, approver := item.Manifest.ID, item.Generation, item.ApprovedBy

	return LoginAuthority{
		provider: provider,
		revalidate: func(tx *gorm.DB) error {
			current, err := loginPlugins(tx, id)
			if err != nil {
				return err
			}

			if len(current) != 1 || current[0].Generation != generation || current[0].ApprovedBy != approver || current[0].LoginProviderID() != provider {
				return ErrAuthentication
			}

			return nil
		},
	}
}
