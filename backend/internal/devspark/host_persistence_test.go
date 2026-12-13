//go:build !production

package devspark

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
	spark "campfire/internal/spark/runtime"
)

// A directory at the destination rejects the inventory rename even as root.
func blockHostSave(t *testing.T, h *containerHost, name string) func() {
	t.Helper()

	path := h.path("containers", name+".json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}

	return func() {
		t.Helper()

		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}

		if err := os.Rename(path+".saved", path); err != nil {
			t.Fatal(err)
		}
	}
}

type processObservation struct {
	state spark.ProcessState
	logs  string
}

func observeHost(t *testing.T, h *containerHost, name string) processObservation {
	t.Helper()

	state, err := h.InspectProcess(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}

	logs, err := h.TimestampedLogs(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}

	return processObservation{state, logs}
}

func checkReopenedHost(t *testing.T, h *containerHost, name string, want processObservation) {
	t.Helper()

	next, err := newContainerHost(h.dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()

	if got := observeHost(t, next, name); got != want {
		t.Fatalf("reopened host: %+v, want %+v", got, want)
	}
}

func checkHostEvents(t *testing.T, h *containerHost, want ...string) {
	t.Helper()

	actions := make([]string, len(h.events))
	for i, e := range h.events {
		actions[i] = e.Action
	}

	if !slices.Equal(actions, want) {
		t.Fatalf("events = %v, want %v", actions, want)
	}
}

func checkNotWoken(t *testing.T, channels ...<-chan struct{}) {
	t.Helper()

	for _, ch := range channels {
		select {
		case <-ch:
			t.Fatal("failed transition signaled an observer")
		default:
		}
	}
}

func TestStartSaveFailureLeavesNoTrace(t *testing.T) {
	const name, output = "campfire-game", "startup line\n"

	d := deployment("spark", "game")

	h, err := newContainerHost(t.TempDir(), Options{StartLogs: func(model.RuntimeConfiguration) string { return output }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()

	if err := h.PullImage(t.Context(), d.Configuration.Image, io.Discard); err != nil {
		t.Fatal(err)
	}

	if err := h.CreateGame(t.Context(), spark.GameContainerSpec{Deployment: d}); err != nil {
		t.Fatal(err)
	}

	logDir := filepath.Join(h.volume(d.ServerID), "logs")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(logDir, "latest.log")
	if err := os.WriteFile(logPath, []byte("previous game log"), 0600); err != nil {
		t.Fatal(err)
	}

	before := observeHost(t, h, name)
	wake, eventWake := h.containers[name].wake, h.eventWake

	restore := blockHostSave(t, h, name)
	if err := h.StartContainer(t.Context(), name); err == nil {
		t.Fatal("start succeeded without replacing the inventory")
	}

	restore()

	if got := observeHost(t, h, name); got != before || h.gameRun(d.ServerID) != nil {
		t.Fatalf("failed start became visible: %+v -> %+v", before, got)
	}

	checkNotWoken(t, wake, eventWake)
	checkHostEvents(t, h)
	checkReopenedHost(t, h, name, before)

	if data, err := os.ReadFile(logPath); err != nil || string(data) != "previous game log" {
		t.Fatalf("failed start changed volume log: %q, %v", data, err)
	}

	if err := h.StartContainer(t.Context(), name); err != nil {
		t.Fatal(err)
	}

	after := observeHost(t, h, name)
	if !after.state.Running || h.gameRun(d.ServerID) == nil || after.logs != after.state.StartedAt.Format(time.RFC3339Nano)+" "+output {
		t.Fatalf("retry did not publish one start: %+v", after)
	}

	checkHostEvents(t, h, "start")

	// A process killed before publishing the mirror leaves a partial
	// sibling, not a partial latest.log. Reopen must reclaim only that file.
	stage := filepath.Join(logDir, gameLogStage)
	if err := os.WriteFile(stage, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}

	checkReopenedHost(t, h, name, after)

	if _, err := os.Lstat(stage); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted log stage survived reopen: %v", err)
	}

	if data, err := os.ReadFile(logPath); err != nil || string(data) != output {
		t.Fatalf("retried start volume log: %q, %v", data, err)
	}
}

func TestStartGameLogPermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		// Run through an inherited fd even when Go's build cache is private.
		bin, err := os.Open("/proc/self/exe")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = bin.Close() }()

		cmd := exec.CommandContext(t.Context(), "/proc/self/fd/3", "-test.run=^TestStartGameLogPermissions$")
		cmd.ExtraFiles = []*os.File{bin}

		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("unprivileged startup: %v\n%s", err, out)
		}

		return
	}

	for _, tc := range []struct {
		name, readOnly, wantLog string
	}{
		{"read-only log directory", "logs", "previous log"},
		{"read-only volume root", ".", "Server ready\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTestRuntime(t)
			d := deployment("spark", "game")
			install(t, r, d)
			volume := r.nodes["spark"].host.volume(d.ServerID)

			logPath := filepath.Join(volume, "logs", "latest.log")
			if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(logPath, []byte("previous log"), 0600); err != nil {
				t.Fatal(err)
			}

			readOnly := filepath.Join(volume, tc.readOnly)
			if err := os.Chmod(readOnly, 0555); err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() { _ = os.Chmod(readOnly, 0700) })

			lifecycleAction(t, r, model.ServerActionStart, "start", "")
			awaitSuccess(t, r, "spark", "game")

			got := lifecycleAction(t, reopenRuntime(t, r), model.ServerActionStatus, "", "")
			if got.State != model.RuntimeStateRunning || got.ActiveRevision != model.ContainerRevision(d) || got.RunningResources == nil || got.RunningResources.MemoryMB != d.Configuration.MemoryMB {
				t.Fatalf("committed start did not survive reopen: %+v", got)
			}

			if b, err := os.ReadFile(logPath); err != nil || string(b) != tc.wantLog {
				t.Fatalf("latest.log = %q, %v; want %q", b, err, tc.wantLog)
			}
		})
	}
}

func TestExitSaveFailurePreservesExecution(t *testing.T) {
	for _, action := range []string{"managed stop", "console restart"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const name = "campfire-game"

				d := deployment("spark", "game")
				d.Ember.Stop = "quit"
				h := runningGameHost(t, d, Options{})
				before := observeHost(t, h, name)
				run := h.gameRun(d.ServerID)
				wake, eventWake := h.containers[name].wake, h.eventWake

				var tail strings.Builder

				done := make(chan error, 1)
				go func() {
					done <- h.FollowLogOutput(t.Context(), name, before.state.StartedAt, func(text string) error { tail.WriteString(text); return nil })
				}()

				synctest.Wait()

				stop := func() error {
					if action == "console restart" {
						return h.Input(t.Context(), name, "quit")
					}

					return h.StopContainer(t.Context(), spark.ContainerStop{ServerID: d.ServerID, Signal: "SIGKILL"})
				}

				restore := blockHostSave(t, h, name)
				if err := stop(); err == nil {
					t.Fatal("exit succeeded without replacing the inventory")
				}

				restore()

				if got := observeHost(t, h, name); got != before || h.gameRun(d.ServerID) != run {
					t.Fatalf("failed exit changed the running execution: %+v -> %+v", before, got)
				}

				checkNotWoken(t, run, wake, eventWake)
				checkHostEvents(t, h, "start")
				checkReopenedHost(t, h, name, before)

				if err := stop(); err != nil {
					t.Fatal(err)
				}

				synctest.Wait()

				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				default:
					t.Fatal("log follower remained attached after committed exit")
				}

				select {
				case <-run:
				default:
					t.Fatal("retried exit left original execution open")
				}

				after := observeHost(t, h, name)
				checkReopenedHost(t, h, name, after)

				if action == "console restart" {
					checkHostEvents(t, h, "start", "die", "start")

					if !after.state.Running || !after.state.StartedAt.After(before.state.StartedAt) || strings.Count(after.logs, "Game server started.") != 2 || strings.Count(tail.String(), "Game server started.") != 1 || strings.Count(tail.String(), " quit\n") != 1 {
						t.Fatalf("restart retry or old follower crossed execution boundaries: %+v, follower=%q", after, tail.String())
					}
				} else {
					checkHostEvents(t, h, "start", "die")

					if after.state.Status != "exited" || after.state.FinishedAt.IsZero() || h.gameRun(d.ServerID) != nil || tail.String() != before.logs {
						t.Fatalf("retried stop did not end the original execution: %+v, follower=%q", after, tail.String())
					}
				}
			})
		})
	}
}

// Write and traversal suffice for rename, but opening the directory for its
// subsequent sync requires read access. Exercise that exact boundary.
func TestLifecyclePublishesUnsyncedReplacement(t *testing.T) {
	const name = "campfire-game"

	d := deployment("spark", "game")
	h := runningGameHost(t, d, Options{})
	dir := h.path("containers")

	if err := os.Chmod(dir, 0300); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Error(err)
		}
	})

	if f, err := os.Open(dir); err == nil {
		_ = f.Close()

		t.Skip("current user can read a write/search-only directory")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}

	other := deployment("spark", "new")
	if err := h.CreateGame(t.Context(), spark.GameContainerSpec{Deployment: other}); !errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		t.Fatalf("create directory sync error = %v", err)
	}

	if _, err := h.RunInstaller(t.Context(), spark.InstallerContainerSpec{Deployment: other, Image: other.Configuration.Image}); !errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		t.Fatalf("installer directory sync error = %v", err)
	}

	for _, created := range []string{"campfire-new", "campfire-new-install"} {
		for range 2 {
			if err := h.RemoveContainer(t.Context(), created, true); !errors.Is(err, os.ErrPermission) {
				t.Fatalf("acknowledged removal of %s before directory sync: %v", created, err)
			}
		}

		if _, err := os.Stat(h.path("containers", created+".json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cleanup left orphan %s: %v", created, err)
		}
	}

	if _, err := h.HasServerContainers(t.Context(), "new"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("confirmed unsynchronized absence: %v", err)
	}

	if err := h.SetRestartPolicy(t.Context(), name, string(model.RestartNever)); !errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		t.Fatalf("restart policy directory sync error = %v", err)
	}

	run := h.gameRun(d.ServerID)
	if err := h.StopContainer(t.Context(), spark.ContainerStop{ServerID: d.ServerID, Signal: "SIGKILL"}); !errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		t.Fatalf("exit directory sync error = %v", err)
	}

	select {
	case <-run:
	default:
		t.Fatal("visible exit failed to retire its execution")
	}

	if err := h.StartContainer(t.Context(), name); !errors.Is(err, agentidentity.ErrUnsyncedReplacement) {
		t.Fatalf("start directory sync error = %v", err)
	}

	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}

	if err := h.RemoveContainer(t.Context(), "campfire-new", true); !errors.Is(err, spark.ErrContainerNotFound) {
		t.Fatalf("removal retry did not confirm absence: %v", err)
	}

	reopened, err := newContainerHost(h.dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()

	if found, err := reopened.HasServerContainers(t.Context(), "new"); found || err != nil {
		t.Fatalf("removed containers after reopen: found=%v err=%v", found, err)
	}

	after := observeHost(t, h, name)
	if !after.state.Running || h.gameRun(d.ServerID) == run {
		t.Fatalf("visible start failed to replace its execution: %+v", after)
	}

	if _, policy, err := h.RestartPolicy(t.Context(), name); err != nil || policy != string(model.RestartNever) {
		t.Fatalf("visible policy replacement rolled back: %q, %v", policy, err)
	}

	checkHostEvents(t, h, "start", "die", "start")
	checkReopenedHost(t, h, name, after)
}

func TestDelayedConsoleExitSaveFailureCanRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const name = "campfire-game"

		d := deployment("spark", "game")
		d.Ember.Stop = "quit"
		d.Configuration.RestartPolicy = model.RestartNever

		h := runningGameHost(t, d, Options{PowerInterval: time.Second})
		if err := h.Input(t.Context(), name, "quit"); err != nil {
			t.Fatal(err)
		}

		before := observeHost(t, h, name) // Stdin was already accepted and persisted.
		run := h.gameRun(d.ServerID)
		restore := blockHostSave(t, h, name)

		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		restore()

		if got := observeHost(t, h, name); got != before || h.gameRun(d.ServerID) != run {
			t.Fatalf("failed asynchronous exit changed the execution: %+v -> %+v", before, got)
		}

		checkNotWoken(t, run)
		checkHostEvents(t, h, "start")

		if err := h.Input(t.Context(), name, "quit"); err != nil {
			t.Fatal(err)
		}

		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()

		after := observeHost(t, h, name)
		if after.state.Status != "exited" {
			t.Fatalf("new console command did not retry failed shutdown: %+v", after)
		}

		checkHostEvents(t, h, "start", "die")
		checkReopenedHost(t, h, name, after)
	})
}
