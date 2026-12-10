package repository_test

import (
	"context"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"

	"gorm.io/gorm"
)

func TestResourceHistorySnapshotDuringRollup(t *testing.T) {
	db, store := resourceHistoryStore(t)

	const (
		from = repository.ResourceBucketSeconds
		to   = from + repository.ResourceBucketSeconds
	)

	saveResourcePoint(t, store, from+10, new(float64(25)), nil, nil)
	saveResourcePoint(t, store, to+10, new(float64(75)), nil, nil) // Keep this newest row raw.

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	// Roll up the sample after History reads the (empty) bucket table but
	// before it reads the raw tail. At READ COMMITTED the sample would vanish.
	var (
		started bool
		queued  chan error
	)

	if err := db.ORM().Callback().Query().Before("gorm:query").Register("test:compact-before-raw-tail", func(tx *gorm.DB) {
		if started || tx.Statement.Table != "server_resource_samples" {
			return
		}

		started = true

		if tx.Name() == "postgres" {
			// Commit before letting the read proceed; taking the writer lock
			// in History would prevent this from finishing before the deadline.
			_ = tx.AddError(store.Rollup(ctx, to))
			return
		}

		// SQLite's sole connection is in the immediate read transaction.
		// Let the writer proceed as soon as History releases it.
		queued = make(chan error, 1)
		go func() { queued <- store.Rollup(ctx, to) }()
	}); err != nil {
		t.Fatal(err)
	}

	points, err := store.History(t.Context(), false, "game", from, to, repository.ResourceBucketSeconds, 1)
	if queued != nil {
		if err := <-queued; err != nil {
			t.Fatal("queued compaction:", err)
		}
	}

	if err != nil {
		t.Fatal(err)
	}

	if len(points) != 1 || points[0].SampleCount != 1 || points[0].Usage.CPUPercent == nil || *points[0].Usage.CPUPercent != 25 {
		t.Fatalf("history lost or duplicated the compacted sample: %+v", points)
	}

	var bucket database.ServerResourceBucket
	if err := db.ORM().Where("server_id = ? AND bucket_start = ?", "game", from).Take(&bucket).Error; err != nil || bucket.SampleCount != 1 {
		t.Fatal("compaction did not commit the sample", bucket.SampleCount, err)
	}
}
