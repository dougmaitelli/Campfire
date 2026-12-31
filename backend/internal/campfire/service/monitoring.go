package service

import (
	"context"
	"math"
	"time"

	"campfire/internal/campfire/pagination"
	accessperm "campfire/internal/campfire/permissions"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

type monitoredServerInfo struct {
	model.ResourceTarget
	ReceivedAt int64          `json:"received_at"`
	Game       *GameStateView `json:"game,omitempty"`
}

// MonitoredServer combines authorized metadata and the latest persisted usage.
type MonitoredServer struct {
	monitoredServerInfo
	Usage model.ResourceUsage `json:"usage"`
}

type monitoringServerSummary struct {
	monitoredServerInfo
	Usage model.ResourceUsageSummary `json:"usage"`
}

// MonitoredSpark includes the collector's fleet-wide usage totals for a node.
type MonitoredSpark struct {
	model.Spark
	Allocated model.ResourceReservation `json:"allocated"`
	Usage     model.ResourceUsage       `json:"usage"`
}

// MonitoringSnapshot omits node inventory for non-administrators.
type MonitoringSnapshot struct {
	Allocated             model.ResourceReservation `json:"allocated"`
	CollectedAt           int64                     `json:"collected_at"`
	SampleIntervalSeconds int64                     `json:"sample_interval_seconds"`
	SampleFreshForSeconds int64                     `json:"sample_fresh_for_seconds"`
	DiskFreshForSeconds   int64                     `json:"disk_fresh_for_seconds"`
	Servers               []MonitoredServer         `json:"servers"`
	Sparks                []MonitoredSpark          `json:"sparks,omitempty"`
	Incomplete            bool                      `json:"incomplete"`
}

func unknownUsage(id string) model.ResourceUsage {
	return model.ResourceUsage{ServerID: id, State: model.RuntimeStateUnknown, ContainerError: "Spark, Docker or usage sampling unavailable.", DiskError: "Game-data size unavailable."}
}

func validUsage(usage model.ResourceUsage) bool {
	if usage.StartedAt < 0 || usage.StoppedAt < 0 || !usage.DiskAccounting.Valid() {
		return false
	}

	if usage.CPUPercent != nil && (math.IsNaN(*usage.CPUPercent) || math.IsInf(*usage.CPUPercent, 0) || *usage.CPUPercent < 0) {
		return false
	}

	if usage.MemoryBytes != nil && *usage.MemoryBytes < 0 || usage.DiskBytes != nil && *usage.DiskBytes < 0 || usage.SampledAt < 0 || usage.DiskSampledAt < 0 || usage.SampleAgeSeconds < 0 || usage.DiskAgeSeconds < 0 {
		return false
	}

	if len(usage.State) > 64 || len(usage.ContainerError) > 256 || len(usage.DiskError) > 256 || len(usage.DiskQuotaError) > 256 {
		return false
	}

	return true
}

// Metrics reads stored measurements; HTTP reads never trigger node sampling.
func (s *ServerLifecycleService) Metrics(ctx context.Context, id string) (model.ResourceUsage, error) {
	if s.History == nil {
		return model.ResourceUsage{}, ErrDeploymentUnavailable
	}

	return s.History.latestUsage(ctx, id)
}

// Monitoring authorizes inventory in one query and loads its latest stored samples.
func (s *ServerLifecycleService) Monitoring(ctx context.Context, principal Principal) (MonitoringSnapshot, error) {
	return s.monitoring(ctx, principal, nil)
}

type monitoringWindow struct {
	pagination.Request
	servers pagination.Page[monitoringServerSummary]
	sparks  *pagination.Page[monitoringSparkSummary]
}

func (s *ServerLifecycleService) monitoring(ctx context.Context, principal Principal, window *monitoringWindow) (MonitoringSnapshot, error) {
	if s.History == nil {
		return MonitoringSnapshot{}, ErrDeploymentUnavailable
	}

	history := s.History

	interval := int64(history.Interval.Seconds())
	snapshot := MonitoringSnapshot{
		CollectedAt:           time.Now().Unix(),
		SampleIntervalSeconds: interval,
		SampleFreshForSeconds: limits.SampleFreshSeconds(interval),
		DiskFreshForSeconds:   limits.DiskFreshSeconds(interval),
		Servers:               []MonitoredServer{},
	}

	var (
		nodes    []model.Spark
		sparkIDs []string
	)
	if window != nil {
		sparkIDs = []string{} // group even a server-only view into one allocation total
	}

	if principal.Admin && principal.Allows(accessperm.SparksManage) {
		if window == nil {
			var err error

			nodes, err = s.Sparks.List(ctx)
			if err != nil {
				return snapshot, err
			}
		} else {
			page, err := history.Store.SparkTargetsPage(ctx, window.Request)
			if err != nil {
				return snapshot, err
			}

			window.sparks = &pagination.Page[monitoringSparkSummary]{Pagination: page.Pagination, Items: make([]monitoringSparkSummary, 0, len(page.Items))}

			nodes = make([]model.Spark, 0, len(page.Items))
			for _, row := range page.Items {
				node := model.Spark{ID: row.ID, Name: row.Name, Disabled: row.Disabled, SparkSettings: model.SparkSettings{CPULimit: row.CPULimit, MemoryMB: row.MemoryMB, DiskMB: row.DiskMB}}
				nodes = append(nodes, s.Sparks.withConnectivity(node, false))
			}
		}
	}

	for _, node := range nodes {
		sparkIDs = append(sparkIDs, node.ID)
	}

	var allocations map[string]model.ResourceReservation

	if principal.tokenAllows(accessperm.ServerView) {
		var err error

		groups := sparkIDs
		if window == nil {
			groups = nil
		}

		allocations, err = history.Store.MonitoringAllocations(ctx, principal.UserID, principal.Admin, groups)
		if err != nil {
			return snapshot, err
		}

		for _, a := range allocations {
			snapshot.Allocated.CPULimit += a.CPULimit
			snapshot.Allocated.MemoryMB += a.MemoryMB
			snapshot.Allocated.DiskMB += a.DiskMB
		}

		var targets []model.ResourceTarget
		if window == nil {
			targets, err = history.Store.Targets(ctx, principal.UserID, principal.Admin)
		} else {
			var page pagination.Page[model.ResourceTarget]

			page, err = history.Store.TargetsPage(ctx, principal.UserID, principal.Admin, window.Request)
			targets = page.Items
			window.servers = pagination.Page[monitoringServerSummary]{Pagination: page.Pagination, Items: make([]monitoringServerSummary, 0, len(targets))}
		}

		if err != nil {
			return snapshot, err
		}

		ids := make([]string, 0, len(targets))
		for _, target := range targets {
			ids = append(ids, target.ID)
		}

		samples, err := history.Store.Latest(ctx, ids)
		if err != nil {
			return snapshot, err
		}

		for _, target := range targets {
			info := monitoredServerInfo{ResourceTarget: target}

			usage := unknownUsage(target.ID)
			if sample, ok := samples[target.ID]; ok && sample.SparkID == target.SparkID {
				usage = ageResourceUsage(sample.Usage, sample.ReceivedAt, snapshot.CollectedAt)
				info.ReceivedAt = sample.ReceivedAt
				// Keep the denominator paired with the measurement. Fleet and
				// Spark allocations above still account for outstanding holds.
				if usage.State == model.RuntimeStateRunning || usage.State == model.RuntimeStatePaused {
					info.CPULimit, info.MemoryMB, info.DiskMB = sample.CPULimit, sample.MemoryMB, sample.DiskMB
				}
			}

			info.Game = s.monitoredGameView(target.ID, target.SparkID, usage, snapshot.SampleIntervalSeconds, snapshot.CollectedAt, window != nil)
			if window == nil {
				snapshot.Servers = append(snapshot.Servers, MonitoredServer{info, usage})
			} else {
				window.servers.Items = append(window.servers.Items, monitoringServerSummary{info, usage.Summary()})
			}
		}
	}

	if nodes != nil {
		if window == nil {
			snapshot.Sparks = make([]MonitoredSpark, 0, len(nodes))
		}

		samples, err := history.Store.LatestSparks(ctx, sparkIDs)
		if err != nil {
			return snapshot, err
		}

		for _, node := range nodes {
			usage := unknownUsage("")
			if sample, ok := samples[node.ID]; ok && node.Connected && !node.Disabled {
				usage = ageResourceUsage(sample.Usage, sample.ReceivedAt, snapshot.CollectedAt)
			}

			if window == nil {
				snapshot.Sparks = append(snapshot.Sparks, MonitoredSpark{Spark: node, Usage: usage, Allocated: allocations[node.ID]})
			} else {
				window.sparks.Items = append(window.sparks.Items, monitoringSparkSummary{
					ResourceReservation: model.ResourceReservation{CPULimit: node.CPULimit, MemoryMB: node.MemoryMB, DiskMB: node.DiskMB},
					ID:                  node.ID, Name: node.Name, Connected: node.Connected, Disabled: node.Disabled,
					Allocated: allocations[node.ID], Usage: usage.Summary(),
				})
			}
		}
	}

	return snapshot, nil
}

func (s *ServerLifecycleService) sparkConnected(sparkID string) bool {
	return s.Sparks != nil && s.Sparks.connectivity != nil && s.Sparks.connectivity.Connected(sparkID)
}

// monitoredGame applies monitoring's sample and connectivity checks to cached game data.
func (s *ServerLifecycleService) monitoredGame(id, sparkID string, usage model.ResourceUsage, interval, now int64) *GameStateView {
	return s.monitoredGameView(id, sparkID, usage, interval, now, false)
}

func (s *ServerLifecycleService) monitoredGameView(id, sparkID string, usage model.ResourceUsage, interval, now int64, countsOnly bool) *GameStateView {
	if s.gameState == nil {
		return nil
	}

	fresh := usage.State == model.RuntimeStateRunning && usage.SampledAt > 0 && usage.ContainerError == "" && usage.SampleAgeSeconds <= limits.SampleFreshSeconds(interval)
	if !s.sparkConnected(sparkID) {
		fresh = false
	}

	return s.gameState.snapshot(id, sparkID, fresh, now, countsOnly)
}

type monitoringSparkSummary struct {
	model.ResourceReservation
	ID        string                     `json:"id"`
	Name      string                     `json:"name"`
	Disabled  bool                       `json:"disabled"`
	Connected bool                       `json:"connected"`
	Allocated model.ResourceReservation  `json:"allocated"`
	Usage     model.ResourceUsageSummary `json:"usage"`
}

// MonitoringPage groups paginated resource summaries with their collection metadata.
type MonitoringPage struct {
	Allocated             model.ResourceReservation                `json:"allocated"`
	CollectedAt           int64                                    `json:"collected_at"`
	SampleIntervalSeconds int64                                    `json:"sample_interval_seconds"`
	SampleFreshForSeconds int64                                    `json:"sample_fresh_for_seconds"`
	DiskFreshForSeconds   int64                                    `json:"disk_fresh_for_seconds"`
	Incomplete            bool                                     `json:"incomplete"`
	Servers               pagination.Page[monitoringServerSummary] `json:"servers"`
	Sparks                *pagination.Page[monitoringSparkSummary] `json:"sparks,omitempty"`
}

// MonitoringPage returns server summaries visible to the principal and includes
// Spark summaries for administrators with permission to manage Sparks.
func (s *ServerLifecycleService) MonitoringPage(ctx context.Context, principal Principal, request pagination.Request) (MonitoringPage, error) {
	window := monitoringWindow{Request: request, servers: pagination.New[monitoringServerSummary](nil, request, 0)}

	snapshot, err := s.monitoring(ctx, principal, &window)
	if err != nil {
		return MonitoringPage{}, err
	}

	return MonitoringPage{
		Allocated:             snapshot.Allocated,
		CollectedAt:           snapshot.CollectedAt,
		SampleIntervalSeconds: snapshot.SampleIntervalSeconds,
		SampleFreshForSeconds: snapshot.SampleFreshForSeconds,
		DiskFreshForSeconds:   snapshot.DiskFreshForSeconds,
		Incomplete:            snapshot.Incomplete,
		Servers:               window.servers,
		Sparks:                window.sparks,
	}, nil
}
