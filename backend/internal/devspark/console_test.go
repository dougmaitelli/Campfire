//go:build !production

package devspark

import (
	"campfire/internal/shared/model"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A running game's stream stays open; stop reading as soon as its history arrives.
func assertConsoleContains(t *testing.T, r *Runtime, spark, server, want string) {
	t.Helper()

	snapshot := action(t, r, spark, model.RuntimeRequest{ServerID: server, Action: model.ServerActionLogs})
	if !strings.Contains(snapshot.Logs, want) {
		t.Errorf("snapshot %q does not contain %q", snapshot.Logs, want)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	var out strings.Builder

	found := errors.New("received expected history")

	err := r.Console(ctx, spark, server, func(event model.ConsoleEvent) error {
		out.WriteString(event.Content)

		if strings.Contains(out.String(), want) {
			return found
		}

		return nil
	})
	if !errors.Is(err, found) {
		t.Fatalf("stream %q does not contain %q: %v", out.String(), want, err)
	}
}

func TestSameVersionSparkReinstallReplacesConsoleTransport(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))
	lifecycleAction(t, r, model.ServerActionStart, "start", "")
	awaitSuccess(t, r, "spark", "game")

	if err := r.ReinstallSpark(t.Context(), "spark", fixtureSparkVersion); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	attached := make(chan struct{}, 1)

	ended := make(chan error, 1)
	go func() {
		ended <- r.Console(ctx, "spark", "game", func(event model.ConsoleEvent) error {
			if strings.Contains(event.Content, "Server ready") {
				select {
				case attached <- struct{}{}:
				default:
				}
			}

			return nil
		})
	}()

	select {
	case <-attached:
	case err := <-ended:
		t.Fatalf("old stream ended before reinstall: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if err := r.ReinstallSpark(ctx, "spark", fixtureSparkVersion); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("old stream was not disconnected by reinstall: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("reinstall left the old console attached")
	}

	if _, version, _ := r.SparkFeatures("spark"); version != fixtureSparkVersion {
		t.Fatalf("replacement reported version %q", version)
	}

	assertConsoleContains(t, r, "spark", "game", "Server ready")
}

func TestConsoleAfterRejectedSteamUpdateShowsRunningGame(t *testing.T) {
	r := newTestRuntime(t)
	d := deployment("spark", "game")
	d.Configuration.DiskMB = 16
	d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 90}
	install(t, r, d)
	lifecycleAction(t, r, model.ServerActionStart, "start", "")
	awaitSuccess(t, r, "spark", "game")

	world := strings.Repeat("w", 1<<20)
	upload := stageGameFile(t, r, "game", "world", world, int64(len(world)))
	uploadFileOp(t, r, model.FileOperationUploadCommit, upload)

	d.Configuration.DiskMB = 1
	deploy(t, r, d)
	lifecycleAction(t, r, model.ServerActionUpdate, "oversized", "")

	if s := awaitIdle(t, r, "spark", "game"); s.OperationState != model.OperationFailed || s.State != model.RuntimeStateRunning || !strings.Contains(s.Error, "disk allocation") {
		t.Fatalf("expected preflight to reject update before stopping the game: %+v", s)
	}

	assertConsoleContains(t, r, "spark", "game", "Server ready")
}

func TestConsoleAfterBackupBeforeFirstStartShowsInstaller(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))
	lifecycleAction(t, r, model.ServerActionBackup, "backup", "")
	awaitSuccess(t, r, "spark", "game")
	r = reopenRuntime(t, r)

	assertConsoleContains(t, r, "spark", "game", "Installation complete")
}

func TestConsoleDeliversGameCommandsAndStops(t *testing.T) {
	r := newTestRuntime(t)
	install(t, r, deployment("spark", "game"))
	lifecycleAction(t, r, model.ServerActionStart, "start", "")
	awaitIdle(t, r, "spark", "game")

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()

	events := make(chan model.ConsoleEvent, 16)
	done := make(chan error, 1)

	go func() {
		defer close(events)

		done <- r.Console(ctx, "spark", "game", func(e model.ConsoleEvent) error {
			select {
			case events <- e:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()

	next := func() model.ConsoleEvent {
		t.Helper()

		select {
		case e, ok := <-events:
			if !ok {
				t.Fatalf("console returned before terminal event: %v", <-done)
			}

			return e
		case <-ctx.Done():
			t.Fatal("console stalled:", ctx.Err())
		}

		return model.ConsoleEvent{}
	}
	if e := next(); !e.Ready {
		t.Fatalf("console did not open: %+v", e)
	}

	waitForContent := func(content string) {
		t.Helper()

		var out strings.Builder
		for !strings.Contains(out.String(), content) {
			e := next()
			if e.End || e.Error != "" {
				t.Fatalf("console closed early: %+v", e)
			}

			out.WriteString(e.Content)
		}
	}
	// Ready authorizes the stream; the startup line proves it actually attached.
	waitForContent("Server ready")
	lifecycleAction(t, r, model.ServerActionCommand, "", "hello")
	waitForContent("hello")
	lifecycleAction(t, r, model.ServerActionStop, "stop", "")

	for {
		e := next()
		if e.Error != "" {
			t.Fatal(e.Error)
		}

		if e.End {
			break
		}
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}

		for event := range events {
			t.Fatalf("event after terminal frame: %+v", event)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
func TestCloseDrainsHeldInstallerConsole(t *testing.T) {
	r := newTestRuntime(t)
	deploy(t, r, deployment("spark", "game"))
	r.HoldNextInstall("game")
	lifecycleAction(t, r, model.ServerActionInstall, "held", "")

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()

	content := make(chan string, 1)

	done := make(chan error, 1)
	go func() {
		done <- r.Console(ctx, "spark", "game", func(e model.ConsoleEvent) error {
			if e.Content != "" {
				select {
				case content <- e.Content:
				default:
				}
			}

			return nil
		})
	}()

	select {
	case <-content:
	case err := <-done:
		t.Fatalf("held install ended: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	r.Close()

	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("close left console active")
	}
}
