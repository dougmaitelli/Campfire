//go:build !production

package devspark

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/shared/model"
	spark "campfire/internal/spark/runtime"
)

func TestConsoleExitUsesCurrentRestartPolicy(t *testing.T) {
	for _, tc := range []struct {
		name            string
		initial, update model.RestartPolicy
		delay           time.Duration
		restart         bool
	}{
		{"default", "", "", 0, true},
		{"enable while shutting down", model.RestartNever, model.RestartUnlessStopped, time.Second, true},
		{"disable while shutting down", model.RestartUnlessStopped, model.RestartNever, time.Second, false},
		{"on failure excludes clean exits", model.RestartOnFailure, "", time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := deployment("spark", "game")
				d.Configuration.RestartPolicy = tc.initial
				d.Ember.Stop = "quit"
				h := runningGameHost(t, d, Options{PowerInterval: tc.delay})

				const name = "campfire-game"

				before, err := h.InspectProcess(t.Context(), name)
				if err != nil {
					t.Fatal(err)
				}

				oldRun := h.gameRun(d.ServerID)

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				var (
					events    []spark.ContainerEvent
					console   strings.Builder
					followers sync.WaitGroup
				)
				followers.Go(func() {
					err := h.FollowCrashEvents(ctx, func(e spark.ContainerEvent) error { events = append(events, e); return nil })
					if !errors.Is(err, context.Canceled) {
						t.Errorf("event stream: %v", err)
					}
				})
				followers.Go(func() {
					err := h.Follow(ctx, name, func(chunk string) error { console.WriteString(chunk); return nil })
					if err != nil && !errors.Is(err, context.Canceled) {
						t.Errorf("console stream: %v", err)
					}
				})
				synctest.Wait()
				time.Sleep(time.Second)

				if err := h.Input(t.Context(), name, "quit"); err != nil {
					t.Fatal(err)
				}

				if tc.update != "" {
					if err := h.SetRestartPolicy(t.Context(), before.ID, string(tc.update)); err != nil {
						t.Fatal(err)
					}
				}

				synctest.Wait()
				time.Sleep(tc.delay)
				synctest.Wait()
				cancel()
				followers.Wait()

				select {
				case <-oldRun:
				default:
					t.Fatal("original game run was not retired")
				}
				// Reopen the inventory independently: automatic restarts must survive a node reconnect.
				next, err := newContainerHost(h.dir, Options{})
				if err != nil {
					t.Fatal(err)
				}
				defer next.close()

				after, err := next.InspectProcess(t.Context(), before.ID)
				if err != nil {
					t.Fatal(err)
				}

				want := []string{"start", "die"}
				starts := 1

				if tc.restart {
					want = append(want, "start")
					starts++

					if !after.Running || !after.StartedAt.After(before.StartedAt) || !after.FinishedAt.IsZero() || h.gameRun(d.ServerID) == nil || h.gameRun(d.ServerID) == oldRun {
						t.Fatalf("not a new running process: %+v -> %+v", before, after)
					}
				} else if after.Status != "exited" || !after.FinishedAt.After(before.StartedAt) || h.gameRun(d.ServerID) != nil {
					t.Fatalf("expected a terminal clean exit: %+v", after)
				}

				actions := make([]string, 0, len(events))
				for _, e := range events {
					actions = append(actions, e.Action)
					if e.ContainerID != before.ID || (e.Action == "die" && e.ExitCode != 0) {
						t.Fatalf("unexpected process event: %+v", e)
					}
				}

				if !slices.Equal(actions, want) || strings.Count(console.String(), "Game server started.") != starts {
					t.Fatalf("process observations: events=%v, console=%q", actions, console.String())
				}
			})
		})
	}
}

func TestRestartPolicySaveFailurePreservesAutomaticRestart(t *testing.T) {
	d := deployment("spark", "game")
	d.Ember.Stop = "quit"
	h := runningGameHost(t, d, Options{})

	const name = "campfire-game"

	before, err := h.InspectProcess(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}

	restore := blockHostSave(t, h, name)
	if err := h.SetRestartPolicy(t.Context(), before.ID, string(model.RestartNever)); err == nil {
		t.Fatal("restart policy update succeeded without persisting")
	}

	restore()

	if err := h.Input(t.Context(), name, "quit"); err != nil {
		t.Fatal(err)
	}

	after, err := h.InspectProcess(t.Context(), before.ID)
	if err != nil || !after.Running || !after.StartedAt.After(before.StartedAt) {
		t.Fatalf("failed policy update suppressed restart: %+v -> %+v, %v", before, after, err)
	}
}

func TestManagedStopOverridesPendingConsoleExit(t *testing.T) {
	for _, signal := range []string{"SIGTERM", "SIGKILL"} {
		t.Run(signal, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := deployment("spark", "game")
				d.Ember.Stop = "quit"

				h := runningGameHost(t, d, Options{PowerInterval: 5 * time.Second})
				if err := h.Input(t.Context(), "campfire-game", "quit"); err != nil {
					t.Fatal(err)
				}

				time.Sleep(time.Second)

				if err := h.StopContainer(t.Context(), spark.ContainerStop{ServerID: d.ServerID, Signal: signal}); err != nil {
					t.Fatal(err)
				}

				time.Sleep(5 * time.Second)

				if state, err := h.ContainerStatus(t.Context(), "campfire-game"); state != "exited" || err != nil {
					t.Fatalf("after managed stop: %q, %v", state, err)
				}
			})
		})
	}
}

func TestInstallerNeverRestartsWithGamePolicy(t *testing.T) {
	d := deployment("spark", "game")

	h, err := newContainerHost(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()

	if _, err := h.RunInstaller(t.Context(), spark.InstallerContainerSpec{Deployment: d, Volume: t.TempDir(), Image: d.Ember.Installer.Image}); err != nil {
		t.Fatal(err)
	}

	const name = "campfire-game-install"
	if state, err := h.ContainerStatus(t.Context(), name); state != "exited" || err != nil {
		t.Fatalf("completed installer: %q, %v", state, err)
	}

	if _, policy, err := h.RestartPolicy(t.Context(), name); policy != string(model.RestartNever) || err != nil {
		t.Fatalf("installer policy: %q, %v", policy, err)
	}
}

// The first Err call admits the request to the inventory lock. Record that it
// passed before allowing the test to cancel while the lock is unavailable.
type startAdmissionContext struct {
	context.Context
	admitted chan struct{}
	once     sync.Once
}

func (c *startAdmissionContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.admitted) })

	return err
}

func TestStartCancelledDuringInventoryWait(t *testing.T) {
	d := deployment("spark", "game")

	h, err := newContainerHost(t.TempDir(), Options{StartLogs: func(model.RuntimeConfiguration) string { return "new run" }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()

	const name = "campfire-game"

	if err := h.PullImage(t.Context(), d.Configuration.Image, io.Discard); err != nil {
		t.Fatal(err)
	}

	if err := h.CreateGame(t.Context(), spark.GameContainerSpec{Deployment: d}); err != nil {
		t.Fatal(err)
	}

	logDir := filepath.Join(h.volume("game"), "logs")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(logDir, "latest.log")
	if err := os.WriteFile(logPath, []byte("previous run"), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	admission := &startAdmissionContext{Context: ctx, admitted: make(chan struct{})}

	h.mu.Lock()

	done := make(chan error, 1)
	go func() { done <- h.StartContainer(admission, name) }()

	<-admission.admitted
	cancel()
	h.mu.Unlock()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("start after cancellation: %v", err)
	}

	if state, err := h.ContainerStatus(t.Context(), name); state != "created" || err != nil {
		t.Fatalf("cancelled start changed live state: %q, %v", state, err)
	}

	next, err := newContainerHost(h.dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()

	if state, err := next.ContainerStatus(t.Context(), name); state != "created" || err != nil {
		t.Fatalf("cancelled start changed saved state: %q, %v", state, err)
	}

	if data, err := os.ReadFile(logPath); string(data) != "previous run" || err != nil {
		t.Fatalf("cancelled start replaced the game log: %q, %v", data, err)
	}
}
