package service

import (
	"context"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
)

// Pages discovers enabled panel pages in the caller's own browser session.
func (s *PluginService) Pages(ctx context.Context, principal Principal, server string) ([]repository.PluginPage, error) {
	if !principal.ownSession() {
		return nil, repository.ErrAccessDenied
	}

	return s.store.Pages(ctx, server, principal.UserID)
}

// PageDocument returns only the selected bundled document. Callers never
// receive the installation archive, other entries, settings or credentials.
func (s *PluginService) PageDocument(ctx context.Context, principal Principal, target repository.PageTarget) (string, error) {
	if !principal.ownSession() {
		return "", repository.ErrAccessDenied
	}

	row, page, err := s.store.Page(ctx, target, principal.UserID)
	if err != nil {
		return "", err
	}

	return s.modules.PageDocument(target.PluginID, row.Digest, page.Entry)
}

// PageServerInfo is the intersection of server viewer data and approved
// plugin read capabilities. Never serialize the full server or guest context.
type PageServerInfo struct {
	ID        string                         `json:"id,omitempty"`
	Name      string                         `json:"name,omitempty"`
	State     string                         `json:"state,omitempty"`
	Metrics   *pluginruntime.ServerMetrics   `json:"metrics,omitempty"`
	GameState *pluginruntime.ServerGameState `json:"game_state,omitempty"`
}

// PageServer rechecks the assignment, viewer and package on each bridge read.
func (s *PluginService) PageServer(ctx context.Context, principal Principal, target repository.PageTarget) (PageServerInfo, error) {
	if !principal.ownSession() || target.ServerID == "" {
		return PageServerInfo{}, repository.ErrAccessDenied
	}

	row, _, err := s.store.Page(ctx, target, principal.UserID)
	if err != nil {
		return PageServerInfo{}, err
	}

	projection := plugins.Manifest{Permissions: row.Manifest.PageReadPermissions()}
	if len(projection.Permissions) == 0 {
		return PageServerInfo{}, repository.ErrAccessDenied
	}

	info, err := s.serverInfo(ctx, target.ServerID, projection)
	if err != nil {
		return PageServerInfo{}, err
	}

	result := PageServerInfo{Metrics: info.Metrics, GameState: info.GameState}
	if projection.Allows(plugins.PermissionServerRead) {
		result.ID, result.Name, result.State = info.ID, info.Name, info.State
	}

	return result, nil
}
