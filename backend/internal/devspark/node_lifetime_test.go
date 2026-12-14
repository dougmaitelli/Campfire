//go:build !production

package devspark

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"

	"gorm.io/gorm"
)

func registerTestSparks(t *testing.T, db *gorm.DB, ids ...string) {
	t.Helper()

	store := repository.NewSparkRepository(db)
	for _, id := range ids {
		if err := store.Create(t.Context(), model.Spark{ID: id, Name: id, CreatedAt: time.Unix(1, 0)}); err != nil {
			t.Fatal(err)
		}
	}
}

func subscribeSparkLogs(ctx context.Context, t *testing.T, r *Runtime, id string) <-chan error {
	t.Helper()

	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- r.SparkLogs(ctx, id, func(e model.ConsoleEvent) error {
			if e.Ready {
				close(ready)
			}

			return nil
		})
	}()

	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("log session ended before it opened: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	return done
}

func awaitNodeCancellation(ctx context.Context, t *testing.T, done <-chan error) {
	t.Helper()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected session cancellation, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("node did not cancel its session")
	}
}

func TestSparkDeletionDrainsNodeAndRejectsStaleCalls(t *testing.T) {
	r := newTestRuntime(t, "spark", "other")
	sparks := service.NewSparkService(repository.NewSparkRepository(r.db), r)

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()

	// The panel placement is gone, but the host still has a deployment and a
	// live installer. Retire it without touching the neighboring Spark.
	d := deployment("spark", "game")
	d.Configuration.GameIntegration = true
	deploy(t, r, d)
	r.HoldNextInstall("game")
	lifecycleAction(t, r, model.ServerActionInstall, "held", "")
	awaitInstallerOutput(t, r)
	logs := subscribeSparkLogs(ctx, t, r, "spark")
	entered, published := make(chan struct{}), make(chan error, 1)

	go func() {
		p := model.GamePublication{Version: 1, State: &model.GameState{Players: new(1)}}
		published <- r.PublishGame(ctx, "spark", "game", p, func(ctx context.Context, _ string, _ protocol.GameFrame) error {
			close(entered)
			<-ctx.Done()

			return ctx.Err()
		})
	}()

	select {
	case <-entered:
	case err := <-published:
		t.Fatalf("publication failed before delivery: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if err := sparks.Delete(ctx, "spark"); err != nil {
		t.Fatal(err)
	}

	awaitNodeCancellation(ctx, t, logs)
	awaitNodeCancellation(ctx, t, published)

	data, err := os.ReadFile(filepath.Join(r.root, "nodes", "spark", "runtime", "game", "state.json"))
	if err != nil {
		t.Fatal(err)
	}

	var saved struct{ Status model.RuntimeStatus }
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}

	if saved.Status.Busy || saved.Status.OperationID != "held" || saved.Status.OperationState != model.OperationFailed && saved.Status.OperationState != model.OperationInterrupted {
		t.Fatalf("deletion did not join the installer and persist its final receipt: %+v", saved.Status)
	}

	for pass := range 2 {
		if pass == 1 {
			r = reopenRuntime(t, r)
		}

		if version, _, _ := r.SparkFeatures("spark"); version != 0 || r.Connected("spark") {
			t.Fatal("deleted Spark reappeared during feature negotiation")
		}

		if _, err := r.ReadDiagnostics(ctx, "spark"); err == nil {
			t.Fatal("stale command recreated a deleted Spark")
		}

		if _, err := r.ReadDiagnostics(ctx, "other"); err != nil {
			t.Fatalf("unrelated Spark lost connectivity: %v", err)
		}
	}
}

func TestDisabledSparkDisconnectsWithoutStoppingHost(t *testing.T) {
	r := newTestRuntime(t)
	store := repository.NewSparkRepository(r.db)
	sparks := service.NewSparkService(store, r)

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()

	created, err := sparks.Create(ctx, service.CreateSparkInput{Name: "New node"})
	if err != nil || !created.Connected {
		t.Fatalf("newly registered Spark did not connect: %+v, %v", created, err)
	}

	id := created.ID
	install(t, r, deployment(id, "existing"))
	deploy(t, r, deployment(id, "game"))
	r.HoldNextInstall("game")
	action(t, r, id, model.RuntimeRequest{ServerID: "game", Action: model.ServerActionInstall, OperationID: "held"})
	logs := subscribeSparkLogs(ctx, t, r, id)
	setDisabled := func(value bool) {
		t.Helper()

		node, err := sparks.Update(ctx, id, service.UpdateSparkInput{Disabled: &value})
		if err != nil || node.Connected == value {
			t.Fatalf("disabled=%t: %+v, %v", value, node, err)
		}
	}
	setDisabled(true)
	awaitNodeCancellation(ctx, t, logs)

	if _, err := r.ReadDiagnostics(ctx, id); err == nil {
		t.Fatal("disabled Spark accepted a command")
	}

	setDisabled(false)

	status := action(t, r, id, model.RuntimeRequest{ServerID: "game", Action: model.ServerActionStatus})
	if !status.Busy || status.OperationID != "held" {
		t.Fatalf("disabling the transport interrupted the installer: %+v", status)
	}

	action(t, r, id, model.RuntimeRequest{ServerID: "game", Action: model.ServerActionKill, OperationID: "stop"})
	awaitIdle(t, r, id, "game")

	if got := fileOn(t, r, id, model.FileOperationRead, model.FileRequest{ServerID: "existing", Path: "server.jar"}); string(got.Data) != "installed" {
		t.Fatalf("re-enabling lost the existing volume: %q", got.Data)
	}

	setDisabled(true)

	r = reopenRuntime(t, r)
	if _, err := r.ReadDiagnostics(ctx, id); err == nil {
		t.Fatal("disabled Spark reconnected after reopening the world")
	}
}
