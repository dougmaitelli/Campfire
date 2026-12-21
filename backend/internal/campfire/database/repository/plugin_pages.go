package repository

import (
	"context"

	"campfire/internal/campfire/database"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/campfire/plugins"

	"gorm.io/gorm"
)

// PluginPage is the navigation projection, not a path into a package.
type PluginPage struct {
	PluginID   string `json:"plugin_id"`
	PluginName string `json:"plugin_name"`
	Revision   string `json:"revision"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Location   string `json:"location"`
}

// Server tabs require both a live installation grant and the viewer's current
// server access. Sidebar pages never inherit a server from the request.
func pageInstallations(tx *gorm.DB, server string, userID int64) (*gorm.DB, string) {
	if server == "" {
		return tx.Model(&database.Plugin{}).Where("plugins.state = ?", plugins.Enabled), "sidebar"
	}

	viewer := pluginActors(tx, accessperm.ServerView).Where("users.id = ?", userID)

	return pluginGrants(tx).Where("g.server_id = ? AND EXISTS (?)", server, viewer), "server"
}

// Pages returns only the page labels available in this navigation surface.
func (r *PluginRepository) Pages(ctx context.Context, server string, userID int64) ([]PluginPage, error) {
	query, location := pageInstallations(r.db.WithContext(ctx), server, userID)

	manifest := pluginManifestJSON(query)
	name := jsonText(query, manifest, "name")

	// Expand only the approved navigation entries. Keep manifest order within
	// each plugin and do not transfer unrelated settings, actions or rules.
	if query.Name() == "postgres" {
		document := "CAST(" + manifest + " AS JSONB)"
		query = query.Joins("CROSS JOIN LATERAL jsonb_array_elements("+document+"->'pages') WITH ORDINALITY AS p(value, position)").
			Where(document+"->'permissions' @> jsonb_build_array(CAST(? AS TEXT))", plugins.PermissionPages).
			Order("plugins.id, p.position")
	} else {
		query = query.Joins("CROSS JOIN json_each(plugins.manifest, '$.pages') AS p").
			Where("EXISTS (SELECT 1 FROM json_each(plugins.manifest, '$.permissions') WHERE value = ?)", plugins.PermissionPages).
			Order("plugins.id, p.key")
	}

	pages := []PluginPage{}
	err := query.Select("plugins.id AS plugin_id, plugins.generation AS revision, "+name+" AS plugin_name, "+
		jsonText(query, "p.value", "id")+" AS id, "+jsonText(query, "p.value", "name")+" AS name, "+
		jsonText(query, "p.value", "location")+" AS location").
		Where(jsonText(query, "p.value", "location")+" = ?", location).Find(&pages).Error

	return pages, err
}

// PageTarget binds every document and bridge read to the selected revision.
type PageTarget struct {
	PluginID, PageID, Revision, ServerID string
}

// Page resolves an entry from the installed manifest, never a client filename.
func (r *PluginRepository) Page(ctx context.Context, target PageTarget, userID int64) (database.Plugin, plugins.Page, error) {
	query, location := pageInstallations(r.db.WithContext(ctx), target.ServerID, userID)

	var row database.Plugin

	err := query.Select("plugins.digest, plugins.manifest").
		Where("plugins.id = ? AND plugins.generation = ?", target.PluginID, target.Revision).Find(&row).Error
	if err != nil {
		return database.Plugin{}, plugins.Page{}, err
	}

	if row.Manifest.Allows(plugins.PermissionPages) {
		for _, page := range row.Manifest.Pages {
			if page.ID == target.PageID && page.Location == location {
				return row, page, nil
			}
		}
	}

	return database.Plugin{}, plugins.Page{}, plugins.ErrNotFound
}
