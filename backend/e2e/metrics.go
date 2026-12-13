//go:build e2e && !production

package main

import (
	"context"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

// Stable samples for the preinstalled inventory, independent of the live sampler.
func fixtureUsage(id string, state model.RuntimeState, index int, now int64) model.ResourceUsage {
	cpu, memory, disk := float64(18+index*7), int64(1536+index*512)*1024*1024, int64(4096+index*1024)*1024*1024
	if state != model.RuntimeStateRunning {
		cpu, memory = 0, 0
	}

	return model.ResourceUsage{ServerID: id, State: state, CPUPercent: &cpu, MemoryBytes: &memory, DiskBytes: &disk, SampledAt: now, DiskSampledAt: now}
}

// Seeded screenshots show the same fleet snapshot regardless of sampler timing.
// Use wall time for freshness, not the clock used to date fixture content.
func seedResourceSamples(ctx context.Context, db *database.Database, fixtures []devfixture.Server) error {
	tx := db.ORM().WithContext(ctx)

	var nodes []database.Spark
	if err := tx.Find(&nodes).Error; err != nil {
		return err
	}

	now := time.Now().Unix()

	totals := make(map[string]model.ResourceUsage, len(nodes))
	for _, node := range nodes {
		totals[node.ID] = model.ResourceUsage{State: "connected", CPUPercent: new(float64), MemoryBytes: new(int64), DiskBytes: new(int64), SampledAt: now, DiskSampledAt: now}
	}

	for i, fixture := range fixtures {
		usage := fixtureUsage(fixture.ID, fixture.State, i, now)

		row := database.ServerResourceSample{ServerID: fixture.ID, SparkID: fixture.SparkID, CollectedAt: now, ReceivedAt: now, CPULimit: fixture.CPULimit, MemoryMB: fixture.MemoryMB, DiskMB: fixture.DiskMB, Usage: usage}
		if err := tx.Omit("Server").Create(&row).Error; err != nil {
			return err
		}

		total := totals[fixture.SparkID]
		*total.CPUPercent += *usage.CPUPercent
		*total.MemoryBytes += *usage.MemoryBytes
		*total.DiskBytes += *usage.DiskBytes
	}

	for _, node := range nodes {
		row := database.SparkResourceSample{SparkID: node.ID, CollectedAt: now, ReceivedAt: now, CPULimit: node.CPULimit, MemoryMB: node.MemoryMB, DiskMB: node.DiskMB, Usage: totals[node.ID]}
		if err := tx.Omit("Spark").Create(&row).Error; err != nil {
			return err
		}
	}

	return nil
}
