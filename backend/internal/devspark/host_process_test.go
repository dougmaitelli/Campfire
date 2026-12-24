//go:build !production

package devspark

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
	spark "campfire/internal/spark/runtime"
)

func runningGameHost(t *testing.T, d model.Deployment, opts Options) *containerHost {
	t.Helper()

	h, err := newContainerHost(t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(h.close)

	if err := os.MkdirAll(h.volume(d.ServerID), 0700); err != nil {
		t.Fatal(err)
	}

	if err := h.PullImage(t.Context(), d.Configuration.Image, io.Discard); err != nil {
		t.Fatal(err)
	}

	if err := h.CreateGame(t.Context(), spark.GameContainerSpec{Deployment: d}); err != nil {
		t.Fatal(err)
	}

	if err := h.StartContainer(t.Context(), "campfire-"+d.ServerID); err != nil {
		t.Fatal(err)
	}

	return h
}

func TestConsoleStopAcceptedBeforeShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := deployment("spark", "game")
		d.Ember.Stop = "stop"
		d.Configuration.RestartPolicy = model.RestartNever
		h := runningGameHost(t, d, Options{PowerInterval: 5 * time.Second})

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		if err := h.Input(ctx, "campfire-game", "stop"); err != nil {
			t.Fatalf("console request was not accepted before its deadline: %v", err)
		}

		cancel()
		synctest.Wait()

		logs, err := h.TimestampedLogs(t.Context(), "campfire-game")
		if err != nil || !strings.Contains(logs, " stop\n") || !strings.Contains(logs, " Command accepted.\n") {
			t.Fatalf("accepted stop missing from console: %q, %v", logs, err)
		}

		time.Sleep(4 * time.Second)

		if state, err := h.ContainerStatus(t.Context(), "campfire-game"); err != nil || state != "running" {
			t.Fatalf("process before shutdown delay: %s, %v", state, err)
		}

		// Concurrent stop requests must not extend the original shutdown.
		var repeat sync.WaitGroup
		for range 2 {
			repeat.Go(func() {
				if err := h.Input(t.Context(), "campfire-game", "stop"); err != nil {
					t.Error(err)
				}
			})
		}

		repeat.Wait()
		time.Sleep(time.Second)
		synctest.Wait()

		if state, err := h.ContainerStatus(t.Context(), "campfire-game"); err != nil || state != "exited" {
			t.Fatalf("accepted shutdown after request cancellation: %s, %v", state, err)
		}
	})
}

func TestDelayedStopsDoNotKillReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := deployment("spark", "game")
		d.Ember.Stop = "stop"
		h := runningGameHost(t, d, Options{PowerInterval: time.Minute})

		if err := h.Input(t.Context(), "campfire-game", "stop"); err != nil {
			t.Fatal(err)
		}

		signal := make(chan error, 1)
		go func() {
			signal <- h.StopContainer(t.Context(), spark.ContainerStop{ServerID: "game", Signal: "SIGTERM"})
		}()

		synctest.Wait()

		if err := h.RemoveContainer(t.Context(), "campfire-game", true); err != nil {
			t.Fatal(err)
		}

		h.opts.PowerInterval = 0 // Start the replacement before the old stop deadlines.
		if err := h.CreateGame(t.Context(), spark.GameContainerSpec{Deployment: d}); err != nil {
			t.Fatal(err)
		}

		if err := h.StartContainer(t.Context(), "campfire-game"); err != nil {
			t.Fatal(err)
		}

		time.Sleep(time.Minute)
		synctest.Wait()

		if err := <-signal; err != nil {
			t.Fatal(err)
		}

		if state, err := h.ContainerStatus(t.Context(), "campfire-game"); err != nil || state != "running" {
			t.Fatalf("old process shutdown reached replacement: %s, %v", state, err)
		}
	})
}

func TestPendingConsoleStopSurvivesReopen(t *testing.T) {
	const (
		name  = "campfire-game"
		delay = 10 * time.Second
	)

	for _, tc := range []struct {
		name     string
		policy   model.RestartPolicy
		downtime time.Duration
	}{
		{"remaining-no", model.RestartNever, time.Second},
		{"remaining-unless-stopped", model.RestartUnlessStopped, time.Second},
		{"elapsed-no", model.RestartNever, delay},
		{"elapsed-unless-stopped", model.RestartUnlessStopped, delay},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := deployment("spark", "game")
				d.Ember.Stop = "stop"
				d.Configuration.RestartPolicy = tc.policy
				// The process clock can be frozen far away from the timers' clock.
				opts := Options{PowerInterval: delay, Now: func() time.Time { return time.Unix(1, 0) }}
				h := runningGameHost(t, d, opts)

				before, err := h.InspectProcess(t.Context(), name)
				if err != nil {
					t.Fatal(err)
				}

				deadline := time.Now().Add(delay)

				if err := h.Input(t.Context(), name, "stop"); err != nil {
					t.Fatal(err)
				}

				time.Sleep(2 * time.Second)

				closing := time.Now()

				h.close()

				if time.Since(closing) != 0 {
					t.Fatal("host close waited for the shutdown deadline")
				}

				time.Sleep(tc.downtime)

				// Restore the accepted deadline, even if the new runner has no delay.
				opts.PowerInterval = 0

				next, err := newContainerHost(h.dir, opts)
				if err != nil {
					t.Fatal(err)
				}
				defer next.close()

				if remaining := time.Until(deadline); remaining > 0 {
					if err := next.Input(t.Context(), name, "stop"); err != nil {
						t.Fatal(err)
					}

					time.Sleep(remaining - time.Nanosecond)
					synctest.Wait()

					if got, err := next.InspectProcess(t.Context(), name); err != nil || !got.Running || !got.StartedAt.Equal(before.StartedAt) {
						t.Fatalf("original execution did not last until its deadline: %+v, %v", got, err)
					}

					time.Sleep(time.Nanosecond)
					synctest.Wait()
				}

				after, err := next.InspectProcess(t.Context(), before.ID)
				if err != nil {
					t.Fatal(err)
				}

				if tc.policy == model.RestartNever {
					if after.Status != "exited" || !after.StartedAt.Equal(before.StartedAt) {
						t.Fatalf("accepted shutdown did not exit its original process: %+v", after)
					}
				} else if !after.Running || !after.StartedAt.After(before.StartedAt) {
					t.Fatalf("accepted shutdown did not trigger a new execution: %+v -> %+v", before, after)
				}
			})
		})
	}
}

func TestRestoredConsoleStopDoesNotKillReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			name  = "campfire-game"
			delay = 10 * time.Second
		)

		d := deployment("spark", "game")
		d.Ember.Stop = "stop"
		d.Configuration.RestartPolicy = model.RestartNever

		h := runningGameHost(t, d, Options{PowerInterval: delay})
		if err := h.Input(t.Context(), name, "stop"); err != nil {
			t.Fatal(err)
		}

		h.close()

		next, err := newContainerHost(h.dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer next.close()

		// Replace just the execution, retaining its container's name and ID.
		if err := next.StopContainer(t.Context(), spark.ContainerStop{ServerID: d.ServerID, Signal: "SIGKILL"}); err != nil {
			t.Fatal(err)
		}

		if err := next.StartContainer(t.Context(), name); err != nil {
			t.Fatal(err)
		}

		replacement, err := next.InspectProcess(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}

		next.close()
		time.Sleep(delay)

		restored, err := newContainerHost(h.dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer restored.close()

		if got, err := restored.InspectProcess(t.Context(), replacement.ID); err != nil || !got.Running || !got.StartedAt.Equal(replacement.StartedAt) {
			t.Fatalf("old shutdown reached the replacement execution: %+v -> %+v, %v", replacement, got, err)
		}
	})
}

func TestLiveMinecraftConsoleUsesProcessClock(t *testing.T) {
	started := time.Date(2026, 1, 1, 13, 0, 0, 0, time.UTC)
	now := started
	d := deployment("spark", "game")
	d.Configuration.EmberID = devfixture.CurrentMinecraftEmberID
	h := runningGameHost(t, d, Options{Now: func() time.Time { return now }})

	now = started.Add(time.Second)

	if err := h.Input(t.Context(), "campfire-game", "[12:34:56] chat"); err != nil {
		t.Fatal(err)
	}

	logs, err := h.ContainerLogs(t.Context(), "campfire-game", spark.LogWindow{Since: started, Until: now})
	if err != nil || !strings.Contains(logs, started.Format(time.RFC3339Nano)+" [Server thread/INFO]: Done (") || !strings.Contains(logs, now.Format(time.RFC3339Nano)+" [12:34:56] chat\n") {
		t.Fatalf("live process window lost startup or subsequent input: %q, %v", logs, err)
	}
}

func TestConfigurationExamplesReachReadinessAfterRestart(t *testing.T) {
	r := newTestRuntime(t)
	r.opts.StartLogs = nil // Use the interactive host's actual bundled output.

	for _, id := range []string{restartExampleEmberID, syncExampleEmberID} {
		t.Run(id, func(t *testing.T) {
			d := deployment("spark", id)
			d.Configuration.EmberID = id
			d.Ember.Ready = configurationEmber(id, id).Ready
			install(t, r, d)

			for _, a := range []model.ServerAction{model.ServerActionStart, model.ServerActionRestart} {
				action(t, r, "spark", model.RuntimeRequest{ServerID: id, Action: a, OperationID: string(a)})
				awaitSuccess(t, r, "spark", id)
				awaitGameReadiness(t, r, "spark", id)
			}
		})
	}
}

func TestHistoricalMinecraftFixturesInstallAndReachReadiness(t *testing.T) {
	r := newTestRuntime(t)
	r.opts.StartLogs, r.opts.InstalledFiles = nil, nil

	for _, id := range []string{"mock-minecraft", "mock-current"} {
		t.Run(id, func(t *testing.T) {
			d := deployment("spark", id)
			d.Configuration.EmberID = id
			d.Ember.Ready = configurationEmber(id, id).Ready
			install(t, r, d)

			world := fileOn(t, r, "spark", model.FileOperationReadChunk, model.FileRequest{ServerID: id, Path: "world/level.dat"})
			if string(world.Data) != devfixture.Files()["world/level.dat"] {
				t.Fatal("installer did not produce the Minecraft world")
			}

			if id == "mock-current" {
				action(t, r, "spark", model.RuntimeRequest{ServerID: id, Action: model.ServerActionReinstall, OperationID: "reinstall", Content: "clean"})
				awaitSuccess(t, r, "spark", id)
			}

			action(t, r, "spark", model.RuntimeRequest{ServerID: id, Action: model.ServerActionStart, OperationID: "start"})
			awaitSuccess(t, r, "spark", id)
			awaitGameReadiness(t, r, "spark", id)

			log := fileOn(t, r, "spark", model.FileOperationRead, model.FileRequest{ServerID: id, Path: "logs/latest.log"})
			if string(log.Data) != liveMinecraftStartup {
				t.Fatalf("unexpected installed game log: %q", log.Data)
			}
		})
	}
}

func awaitGameReadiness(t *testing.T, r *Runtime, spark, id string) {
	t.Helper()

	deadline := time.Now().Add(4 * time.Second)

	for {
		s := action(t, r, spark, model.RuntimeRequest{ServerID: id, Action: model.ServerActionStatus})
		if s.State == model.RuntimeStateRunning && s.Ready {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("game not ready: %+v", s)
		}

		time.Sleep(time.Millisecond)
	}
}
