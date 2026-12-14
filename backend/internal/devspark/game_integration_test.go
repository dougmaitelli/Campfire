//go:build !production

package devspark

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/model"
	"campfire/internal/shared/protocol"
	spark "campfire/internal/spark/runtime"
)

// Hold the file worker after real command admission, without depending on the
// size or speed of a filesystem copy. It finishes the real copy on release.
type gatedGameCopy struct {
	*spark.Manager
	started chan struct{}
	release chan struct{}
}

func (g *gatedGameCopy) Files(ctx context.Context, d model.Deployment, q model.FileRequest) (model.FileResult, error) {
	if q.Operation == model.FileOperationCopy {
		close(g.started)

		select {
		case <-ctx.Done():
			return model.FileResult{}, ctx.Err()
		case <-g.release:
		}
	}

	return g.Manager.Files(ctx, d, q)
}

func runningPublisher(t *testing.T) (*Runtime, database.Server) {
	t.Helper()

	r := newTestRuntime(t, "spark", "other")
	// The host clock need not advance between two executions.
	r.opts.Now = func() time.Time { return time.Unix(1700000000, 0) }

	d := deployment("spark", "game")
	d.Configuration.GameIntegration = true

	server := database.Server{ID: d.ServerID, Name: "Game", SparkID: "spark", EmberID: d.Configuration.EmberID, Image: d.Configuration.Image, GameIntegration: true, Variables: map[string]string{}, Ports: []model.ServerPort{}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	for _, row := range []any{
		&database.Ember{ID: server.EmberID, Name: "Game", Definition: model.Ember{Schema: 1}},
		&server,
	} {
		if err := r.db.Omit("Spark", "Ember", "Owner").Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	r.games = &service.GameIntegrationService{Servers: repository.NewServerRepository(r.db), Events: service.NewGameEventService(repository.NewGameEventRepository(r.db))}
	install(t, r, d)
	lifecycleAction(t, r, model.ServerActionStart, "first", "")
	awaitSuccess(t, r, "spark", "game")

	if err := r.gameTick(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}

	lifecycleAction(t, r, model.ServerActionCommand, "", "mock-game pause")

	return r, server
}

func TestGameSessionSurvivesRefusedStatusDuringCopy(t *testing.T) {
	r, _ := runningPublisher(t)
	n := r.nodes["spark"]
	g := &gatedGameCopy{Manager: n.manager, started: make(chan struct{}), release: make(chan struct{})}
	n.store.Runtime = g

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()

	copyDone := make(chan error, 1)

	go func() {
		_, err := r.Files(ctx, "spark", model.FileRequest{ServerID: "game", Operation: model.FileOperationCopy, Path: "server.jar", Destination: "server-copy.jar"})
		copyDone <- err
	}()

	select {
	case <-g.started:
	case err := <-copyDone:
		t.Fatalf("copy failed before admission: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	now := time.Now().Add(time.Minute)
	err := r.gameTick(ctx, now)

	var refusal *protocol.CommandError
	if !errors.As(err, &refusal) || refusal.Code != protocol.CommandErrorCode(model.FileBusy) {
		t.Fatalf("overlapping status poll did not see the copy's admission fence: %v", err)
	}

	close(g.release)

	if err := <-copyDone; err != nil {
		t.Fatal(err)
	}

	checkPausedPublisher(t, r, now)
}

const gameConnected = "Mock game integration connected"

func checkGameEvents(t *testing.T, r *Runtime, now time.Time, want ...string) {
	t.Helper()

	if err := r.gameTick(t.Context(), now); err != nil {
		t.Fatal(err)
	}

	var titles []string
	if err := r.db.Model(&database.GameEvent{}).Where("server_id = ?", "game").Order("id").Pluck("title", &titles).Error; err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(titles, want) {
		t.Fatalf("published events: %v, want %v", titles, want)
	}
}

func checkPausedPublisher(t *testing.T, r *Runtime, now time.Time) {
	t.Helper()
	checkGameEvents(t, r, now, gameConnected) // Still paused even though another event is due.
	lifecycleAction(t, r, model.ServerActionCommand, "", "mock-game resume")
	checkGameEvents(t, r, now, gameConnected, "Alex joined the mock server")
}

func TestGameSessionSurvivesDisconnect(t *testing.T) {
	r, _ := runningPublisher(t)
	now := time.Now().Add(time.Minute)

	r.SetSparkDisabled("spark", true)
	checkGameEvents(t, r, now, gameConnected)
	r.SetSparkDisabled("spark", false)
	checkPausedPublisher(t, r, now)
}

func TestGameSessionSurvivesFailedRestart(t *testing.T) {
	r, _ := runningPublisher(t)
	h := r.nodes["spark"].host

	// Make the host refuse the pre-stop restart-policy update, before the
	// runtime can signal the game. No timing dependency or privileged writes.
	path := h.path("containers", "campfire-game.json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}

	lifecycleAction(t, r, model.ServerActionRestart, "restart", "")

	status := awaitIdle(t, r, "spark", "game")
	if status.OperationState != model.OperationFailed || status.State != model.RuntimeStateRunning {
		t.Fatalf("restart should have failed without stopping the game: %+v", status)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}

	checkPausedPublisher(t, r, time.Now().Add(time.Minute))
}

func TestPausedGamePublishesAfterRestart(t *testing.T) {
	for _, restart := range []string{"between polls", "during poll", "same container"} {
		t.Run(restart, func(t *testing.T) {
			r, _ := runningPublisher(t)
			h := r.nodes["spark"].host
			now := time.Now().Add(time.Minute)

			switch restart {
			case "between polls":
				lifecycleAction(t, r, model.ServerActionRestart, "restart", "")
				awaitSuccess(t, r, "spark", "game")

			case "during poll":
				// Hold real container creation while the agent reports Restarting.
				starting, release := make(chan struct{}), make(chan struct{})

				unblock := sync.OnceFunc(func() { close(release) })
				defer unblock()

				h.opts.StartLogs = func(model.RuntimeConfiguration) string {
					close(starting)
					<-release

					return "Server ready\n"
				}

				lifecycleAction(t, r, model.ServerActionRestart, "restart", "")

				select {
				case <-starting:
				case <-time.After(4 * time.Second):
					t.Fatal("restart did not reach container creation")
				}

				checkGameEvents(t, r, now, gameConnected)
				unblock()
				awaitSuccess(t, r, "spark", "game")

			case "same container":
				before, err := h.InspectProcess(t.Context(), "campfire-game")
				if err != nil {
					t.Fatal(err)
				}

				if err := h.StopContainer(t.Context(), spark.ContainerStop{ServerID: "game", Signal: "SIGKILL"}); err != nil {
					t.Fatal(err)
				}

				if err := h.StartContainer(t.Context(), "campfire-game"); err != nil {
					t.Fatal(err)
				}

				after, err := h.InspectProcess(t.Context(), "campfire-game")
				if err != nil || !after.Running || before.ID != after.ID || !after.StartedAt.After(before.StartedAt) {
					t.Fatalf("expected same container restarted on frozen clock: before=%+v after=%+v err=%v", before, after, err)
				}
			}

			checkGameEvents(t, r, now, gameConnected, gameConnected)
			checkGameEvents(t, r, now.Add(time.Minute), gameConnected, gameConnected, "Alex joined the mock server")
		})
	}
}

func TestGameSessionEndsOnConfirmedStopRemovalOrMove(t *testing.T) {
	for _, change := range []string{"stop", "remove", "move"} {
		t.Run(change, func(t *testing.T) {
			r, server := runningPublisher(t)

			switch change {
			case "stop":
				lifecycleAction(t, r, model.ServerActionStop, "stop", "")
				awaitSuccess(t, r, "spark", "game")
			case "remove":
				if err := r.db.Delete(&server).Error; err != nil {
					t.Fatal(err)
				}
			case "move":
				// The destination is already running when the next tick sees it.
				if err := r.db.Model(&server).Update("spark_id", "other").Error; err != nil {
					t.Fatal(err)
				}

				d := deployment("other", "game")
				d.Configuration.GameIntegration = true
				install(t, r, d)
				action(t, r, "other", model.RuntimeRequest{ServerID: "game", Action: model.ServerActionStart, OperationID: "first"})
				awaitSuccess(t, r, "other", "game")
			}

			if err := r.gameTick(t.Context(), time.Now()); err != nil {
				t.Fatal(err)
			}

			if change == "move" {
				var events []string
				if err := r.db.Model(&database.GameEvent{}).Where("spark_id = ?", "other").Pluck("title", &events).Error; err != nil {
					t.Fatal(err)
				}

				if !slices.Equal(events, []string{"Mock game integration connected"}) {
					t.Fatalf("old publisher's pause or event sequence survived placement change: %v", events)
				}
			} else if r.gameSessions["game"] != nil {
				t.Fatalf("%s kept the old publisher session", change)
			}
		})
	}
}
