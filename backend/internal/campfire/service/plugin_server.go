package service

import (
	"context"
	"time"

	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

// serverInfo snapshots the authorized server at attempt time. Reading the
// snapshot never contacts Spark, even on a scheduled or manual invocation.
func (s *PluginService) serverInfo(ctx context.Context, id string, m plugins.Manifest) (pluginruntime.ServerInfo, error) {
	basic := m.Allows(plugins.PermissionServerRead)
	metrics := m.Allows(plugins.PermissionServerMetrics)
	game := m.Allows(plugins.PermissionServerGameState)
	settings := m.Allows(plugins.PermissionServerSettings)

	if !basic && !metrics && !game && !settings {
		return pluginruntime.ServerInfo{}, nil
	}

	d := s.lifecycle

	server, err := s.store.Server(ctx, id)
	if err != nil {
		return pluginruntime.ServerInfo{}, err
	}

	info := pluginruntime.ServerInfo{ID: server.ID}

	game = game && server.GameIntegration && d.gameState != nil
	if basic || game {
		status, _ := d.cachedStatus(id, server.SparkID)
		if basic {
			info.Name = server.Name
			info.State = string(status.State)
		}

		game = game && status.State == model.RuntimeStateRunning
	}

	if settings {
		info.Settings = &pluginruntime.ServerSettings{
			CPULimit: server.CPULimit, MemoryMB: server.MemoryMB, DiskMB: server.DiskMB,
			RestartPolicy: string(server.RestartPolicy.Effective()), GameIntegration: server.GameIntegration,
		}
	}

	if (!metrics && !game) || d.History == nil || !d.sparkConnected(server.SparkID) {
		return info, nil
	}

	rows, err := d.History.Store.Latest(ctx, []string{id})
	if err != nil {
		return pluginruntime.ServerInfo{}, err
	}

	row, ok := rows[id]
	if !ok || row.SparkID != server.SparkID {
		return info, nil
	}

	now := time.Now().Unix()
	usage := ageResourceUsage(row.Usage, row.ReceivedAt, now)

	if metrics {
		info.Metrics = pluginMetrics(usage, int64(d.History.Interval.Seconds()))
	}

	if game {
		info.GameState = d.pluginGameState(id, server.SparkID, usage, now)
	}

	return info, nil
}

func (s *ServerLifecycleService) pluginGameState(id, sparkID string, usage model.ResourceUsage, now int64) *pluginruntime.ServerGameState {
	state, _ := s.observeGame(id, sparkID, usage, now).current(now)
	if state == nil || (state.Players == nil && state.Capacity == nil && len(state.Fields) == 0) {
		return nil
	}

	return &pluginruntime.ServerGameState{Players: state.Players, Capacity: state.Capacity, Fields: state.Fields}
}

func pluginMetrics(usage model.ResourceUsage, interval int64) *pluginruntime.ServerMetrics {
	var metrics pluginruntime.ServerMetrics
	if usage.SampledAt > 0 && usage.SampleAgeSeconds <= limits.SampleFreshSeconds(interval) && usage.ContainerError == "" {
		metrics.CPUPercent = usage.CPUPercent
		metrics.MemoryBytes = usage.MemoryBytes
	}

	if usage.DiskBytes != nil && usage.DiskSampledAt > 0 && usage.DiskAgeSeconds <= limits.DiskFreshSeconds(interval) && usage.DiskError == "" {
		metrics.DiskBytes = usage.DiskBytes
		metrics.DiskAccounting = usage.DiskAccounting.Effective()
	}

	if metrics.CPUPercent == nil && metrics.MemoryBytes == nil && metrics.DiskBytes == nil {
		return nil
	}

	return &metrics
}
