//go:build !production

package devspark

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/devfixture"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
	spark "campfire/internal/spark/runtime"
)

// Crash capture queries the immutable container ID and must not include
// console lines from a subsequent restart, even if they fit the tail.
func TestCrashLogWindowTailsOnlyTheSelectedRun(t *testing.T) {
	start := time.Unix(1_700_000_000, 0).UTC()
	exit := start.Add(time.Second)
	c := &hostContainer{ID: strings.Repeat("a", 64), wake: make(chan struct{})}
	h := &containerHost{containers: map[string]*hostContainer{"campfire-game": c}}
	c.appendLog("old run", start.Add(-time.Second))
	c.appendLog("started", start)
	c.appendLog("error\nexiting", exit)
	c.appendLog("restarted", exit.Add(time.Nanosecond))

	window := spark.LogWindow{Since: start, Until: exit, Tail: 2}
	got, err := h.ContainerLogs(t.Context(), c.ID, window)

	stamp := exit.Format(time.RFC3339Nano) + " "
	if want := stamp + "error\n" + stamp + "exiting\n"; got != want || err != nil {
		t.Fatalf("crash console = %q, %v; want %q", got, err, want)
	}

	window.Tail = 10

	got, err = h.ContainerLogs(t.Context(), c.ID, window)
	if want := start.Format(time.RFC3339Nano) + " started\n" + stamp + "error\n" + stamp + "exiting\n"; got != want || err != nil {
		t.Fatalf("full crash console = %q, %v; want %q", got, err, want)
	}
}

// Hold the sink across a complete restart: new output rotates the old run's
// final lines out of the interactive tail before the monitor can drain them.
func TestMonitorDrainsOnlyItsExecutionAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := deployment("spark", "game")
		d.Ember.Stop = "quit"
		h := runningGameHost(t, d, Options{})

		const name = "campfire-game"

		before, err := h.InspectProcess(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		var output strings.Builder

		attached, checkpoint, resume := make(chan struct{}), make(chan struct{}), make(chan struct{})

		done := make(chan error, 1)
		go func() {
			done <- h.FollowLogOutput(ctx, name, before.StartedAt, func(chunk string) error {
				if output.Len() == 0 {
					close(attached)
				}

				if strings.Contains(chunk, " checkpoint\n") {
					close(checkpoint)

					select {
					case <-resume:
					case <-ctx.Done():
						return ctx.Err()
					}
				}

				output.WriteString(chunk)

				return nil
			})
		}()

		<-attached
		time.Sleep(time.Nanosecond)

		cursor := time.Now()

		if err := h.Input(ctx, name, "checkpoint"); err != nil {
			t.Fatal(err)
		}

		<-checkpoint

		for _, command := range []string{"quit", strings.Repeat("x", limits.LogCaptureBytes)} {
			if err := h.Input(ctx, name, command); err != nil {
				t.Fatal(err)
			}
		}

		close(resume)

		if err := <-done; err != nil {
			t.Fatalf("monitor did not finish at exit: %v", err)
		}

		got := output.String()
		if strings.Count(got, "Game server started.") != 1 || strings.Count(got, " checkpoint\n") != 1 || strings.Count(got, " Command accepted.\n") != 2 || !strings.Contains(got, " quit\n") || strings.Contains(got, "xxx") {
			t.Fatalf("monitor crossed or missed its exit boundary: %.512q", got)
		}

		// The same boundary applies if the restart happened between the
		// monitor's inspection and its first call to follow.
		var late strings.Builder

		err = h.FollowLogOutput(ctx, name, cursor, func(chunk string) error { late.WriteString(chunk); return nil })

		_, want, _ := strings.Cut(got, "\n") // Cursor is after startup.
		if err != nil || late.String() != want {
			t.Fatalf("late attachment = %.512q, %v; want %q", late.String(), err, want)
		}
	})
}

func TestAutomaticRestartDoesNotDuplicateLogAlerts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := deployment("spark", "game")

		d.Ember.Stop = "quit"
		for _, text := range []string{"quit", "new run warning"} {
			d.Ember.LogAlerts = append(d.Ember.LogAlerts, model.LogAlert{Title: text, Message: "Check logs", Severity: model.LogWarning, Phase: model.LogRuntime, Any: []model.LogMatch{{Value: text}}})
		}

		h := runningGameHost(t, d, Options{})

		m := spark.NewWithHost(t.Context(), t.TempDir(), spark.Host{Containers: h})
		defer m.Close()

		if err := m.WatchLogs(d); err != nil {
			t.Fatal(err)
		}

		snapshot := func() *model.LogObservation {
			t.Helper()

			s, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
			if err != nil || s.LogObservation == nil || s.LogObservation.Error != "" {
				t.Fatalf("log observation: %+v, %v", s.LogObservation, err)
			}

			return s.LogObservation
		}

		synctest.Wait()

		first := snapshot().Executions[model.LogRuntime]

		for _, command := range []string{"quit", "new run warning"} {
			if err := h.Input(t.Context(), "campfire-game", command); err != nil {
				t.Fatal(err)
			}
		}

		// Let a stale follower consume anything it can before reconciliation.
		synctest.Wait()
		time.Sleep(31 * time.Second)
		synctest.Wait()

		obs := snapshot()

		second := obs.Executions[model.LogRuntime]
		if first == "" || second == "" || first == second || len(obs.Alerts) != 2 {
			t.Fatalf("expected two runs and two alerts, first=%q, observation=%+v", first, obs)
		}

		want := map[string]string{"quit": first, "new run warning": second}
		for _, alert := range obs.Alerts {
			if execution, ok := want[alert.Line]; !ok || execution != alert.ExecutionID {
				t.Fatalf("misattributed alert: %+v", alert)
			}

			delete(want, alert.Line)
		}
	})
}

func TestImportedMinecraftPrefixCannotAdvanceLiveOutput(t *testing.T) {
	for _, tc := range []struct{ name, start, dated, prefixDay string }{
		{"afternoon restart", "2026-01-02T15:00:00Z", "2026-01-02T15:00:02Z", "2026-01-02"},
		{"midnight restart", "2026-01-03T00:00:00Z", "2026-01-03T00:00:02Z", "2026-01-02"},
		{"no dated tail", "2026-01-02T15:00:00Z", "", "2026-01-02"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, err := time.Parse(time.RFC3339, tc.start)
			if err != nil {
				t.Fatal(err)
			}

			row := newRecord("spark", deployment("spark", "game"))

			row.State, row.StartedAt, row.Logs = model.RuntimeStateRunning, start.Unix(), devfixture.ConsoleLogs
			if tc.dated != "" {
				row.Logs += tc.dated + " historical command\n" + tc.dated + " another command\n"
			}

			dir := t.TempDir()
			if err := seedHost(dir, row, &spark.ImportedLogWindow{}); err != nil {
				t.Fatal(err)
			}

			live := start.Add(time.Minute)

			h, err := newContainerHost(dir, Options{Now: func() time.Time { return live }})
			if err != nil {
				t.Fatal(err)
			}
			defer h.close()

			if err := h.Input(t.Context(), "campfire-game", "live command"); err != nil {
				t.Fatal(err)
			}

			log, err := h.TimestampedLogs(t.Context(), "campfire-game")
			if err != nil || !strings.Contains(log, live.Format(time.RFC3339)+" live command\n") || !strings.Contains(log, tc.prefixDay+"T12:00:04Z [Server thread/INFO]: Done") {
				t.Fatalf("incorrect imported or live timestamp: %q, %v", log, err)
			}

			if tc.dated != "" && !strings.Contains(log, tc.dated+" historical command\n"+tc.dated+" another command\n") {
				t.Fatalf("dated historical lines shifted: %q", log)
			}
		})
	}
}

func TestSeededConsoleUsesMinecraftClockWithoutRewritingUserOutput(t *testing.T) {
	dir := t.TempDir()
	started := time.Date(2026, 1, 1, 23, 59, 0, 0, time.UTC)
	d := deployment("spark", "game")
	row := newRecord("spark", d)
	row.State, row.StartedAt = model.RuntimeStateRunning, started.Unix()

	const chat = "[12:34:56] a player quoted a timestamp"

	row.Logs = devfixture.ConsoleLogs + chat + "\n"
	if err := seedHost(dir, row, nil); err != nil {
		t.Fatal(err)
	}

	h, err := newContainerHost(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}

	logs, err := h.TimestampedLogs(t.Context(), "campfire-game")
	if err != nil {
		t.Fatal(err)
	}

	var sawReady, sawChat bool

	last := started

	for line := range strings.SplitSeq(strings.TrimSuffix(logs, "\n"), "\n") {
		stamp, body, _ := strings.Cut(line, " ")

		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || at.Before(last) {
			t.Fatalf("invalid or reversed timestamp %q after %v", stamp, last)
		}

		if strings.Contains(body, "Done (") {
			sawReady = true

			if at.Format("15:04:05") != "12:00:04" || !strings.HasPrefix(body, "[Server thread/INFO]") {
				t.Fatalf("duplicated or incorrect displayed Minecraft time: %q", line)
			}
		}

		sawChat = sawChat || body == chat
		last = at
	}

	if !sawReady || !sawChat {
		t.Fatalf("missing Minecraft or original chat output: %s", logs)
	}
}
