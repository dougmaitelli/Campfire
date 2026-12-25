//go:build !production

package devmock

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"campfire/internal/campfire/app"
	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/service"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

func jobTestWorld(t *testing.T) (*app.Services, string) {
	t.Helper()

	dir := t.TempDir()

	world, err := devfixture.LockDirectory(dir, false)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(world.Close)

	db, err := database.Open(t.Context(), filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	auth := service.NewAuthService(repository.NewAuthRepository(db.ORM()))

	r, err := openWorld(t.Context(), db.ORM(), auth, world)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(r.Close)

	return app.New(db, auth, app.Options{Runtime: r, StateDir: dir}), dir
}

// Copy validates the destination's negotiated capabilities inside the panel's
// single-connection SQLite transaction. The in-process peer must not re-enter it.
func TestCopySettingsWithCustomRestartPolicy(t *testing.T) {
	panel, _ := jobTestWorld(t)

	source, err := panel.Deployment.Servers.Get(t.Context(), "mock-restart-required")
	if err != nil {
		t.Fatal(err)
	}

	cfg := source.ServerConfiguration
	cfg.Variables = nil // Submit Ember defaults, as the wizard does; hidden values stay server-side.
	cfg.Name, cfg.SparkID, cfg.Ports, cfg.RestartPolicy = "Settings copy", "mock-america", nil, model.RestartNever

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	saved, err := panel.Copies.Create(ctx, source.ID, cfg, 1, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}

	if saved.RestartPolicy != model.RestartNever || saved.SparkID != cfg.SparkID || saved.ID == source.ID {
		t.Fatalf("incorrect destination: %+v", saved)
	}
}

func TestJobsQueueWhileDestinationCannotOpen(t *testing.T) {
	const target = "mock-america"

	for _, kind := range []model.JobType{model.JobCopy, model.JobTransfer} {
		t.Run(string(kind), func(t *testing.T) {
			panel, dir := jobTestWorld(t)
			ctx := t.Context()
			node := filepath.Join(dir, "sparks", "nodes", target)

			path := filepath.Join(node, "container-host", "containers", "invalid.json")
			if kind == model.JobTransfer {
				// Valid host inventory, but a saved deployment cannot restore its monitor.
				path = filepath.Join(node, "servers", target, "invalid.json")
			}

			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
				t.Fatal(err)
			}

			report, err := panel.Deployment.Sparks.Get(ctx, target)
			if err != nil || report.Connected {
				t.Fatalf("destination with unreadable state: %+v, %v", report, err)
			}

			var job database.ServerJob

			switch kind {
			case model.JobCopy:
				saved, err := panel.Copies.Create(ctx, "mock-restart-required", model.ServerConfiguration{SparkID: target}, 1, true, true, nil)
				if err != nil {
					t.Fatal(err)
				}

				rows, err := panel.Copies.Store.Jobs().Page(ctx, saved.ID, []model.JobType{kind}, repository.JobFilter{}, pagination.Request{Page: 1, Size: pagination.DefaultSize})
				if err != nil || len(rows.Items) != 1 {
					t.Fatalf("queued copy: %+v, %v", rows, err)
				}

				job = rows.Items[0].ServerJob
			case model.JobTransfer:
				source, err := panel.Deployment.Servers.Get(ctx, "creative")
				if err != nil {
					t.Fatal(err)
				}

				work, err := panel.Transfers.Begin(ctx, source.ID, target, source.Ports)
				if err != nil {
					t.Fatal(err)
				}

				job, err = panel.Transfers.Store.Jobs().Get(ctx, work.ID)
				if err != nil {
					t.Fatal(err)
				}
			}

			if got := panel.Deployment.Sparks.JobWaitingFor(job); job.Status != model.JobPending || !slices.Equal(got, []string{target}) {
				t.Fatalf("job %s: status %s, waiting for %v", job.ID, job.Status, got)
			}

			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}

			if got := panel.Deployment.Sparks.JobWaitingFor(job); len(got) != 0 {
				t.Fatalf("job did not reconnect after repair: %v", got)
			}
		})
	}
}
