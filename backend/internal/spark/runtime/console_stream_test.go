package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"campfire/internal/shared/model"
)

type startingConsoleDocker struct {
	mu        sync.Mutex
	created   bool
	lookupErr error
	checked   chan struct{}
	followed  chan string
}

func (d *startingConsoleDocker) Run(_ context.Context, _ io.Reader, args ...string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	select {
	case d.checked <- struct{}{}:
	default:
	}

	if d.lookupErr != nil {
		return "", d.lookupErr
	}

	if d.created {
		for _, arg := range args {
			if strings.HasSuffix(arg, "-install$") {
				return "installer-id", nil
			}
		}
	}

	return "", nil
}

func (d *startingConsoleDocker) Follow(_ context.Context, name string, emit func(string) error) error {
	d.followed <- name
	return emit("Installer output\n")
}

func TestConsoleWaitsForInstallerContainer(t *testing.T) {
	m := newTestManager(t.Context(), t.TempDir())
	t.Cleanup(m.Close)

	docker := &startingConsoleDocker{checked: make(chan struct{}, 1), followed: make(chan string, 1)}
	m.Docker = docker
	d := runtimeFixture()

	state, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	state.Status.Busy, state.Status.Operation = true, "install"

	if err := writeAtomic(filepath.Join(m.root(d.ServerID), "installer.log"), []byte("Previous attempt"), 0600); err != nil {
		t.Fatal(err)
	}

	docker.lookupErr = errors.New("container lookup unavailable")
	assertRetainedConsole(t, m, d, "", docker.lookupErr)
	docker.lookupErr = nil

	snapshot, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionLogs})
	if err != nil || strings.Contains(snapshot.Logs, "Previous attempt") {
		t.Fatalf("pending installer snapshot: %q, %v", snapshot.Logs, err)
	}

	select {
	case <-docker.checked: // wait below for the stream's own lookup
	default:
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	finished := make(chan error, 1)

	var output strings.Builder

	go func() {
		finished <- m.StreamConsole(ctx, d, func(text string) error { output.WriteString(text); return nil })
	}()

	select {
	case <-docker.checked:
	case <-ctx.Done():
		t.Fatal("console did not check container")
	}

	select {
	case <-docker.followed:
		t.Fatal("console followed a container before creation")
	default:
	}

	docker.mu.Lock()
	docker.created = true
	docker.mu.Unlock()

	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("console did not follow the created installer")
	}

	select {
	case name := <-docker.followed:
		if name != container(d.ServerID)+"-install" || output.String() != "Installer output\n" {
			t.Fatalf("followed %q with output %q", name, output.String())
		}
	default:
		t.Fatalf("stream returned without following installer: %q", output.String())
	}
}

func TestRestoreConsoleWaitsForInstallerOnlyBeforeInstallation(t *testing.T) {
	m := newTestManager(t.Context(), t.TempDir())
	defer m.Close()

	m.Docker = &startingConsoleDocker{}
	d := runtimeFixture()

	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	e.Status.Busy, e.Status.Operation = true, model.ServerActionRestore

	const tail = "Previous installation\n"

	if err := writeAtomic(filepath.Join(m.root(d.ServerID), "installer.log"), []byte(tail), 0600); err != nil {
		t.Fatal(err)
	}

	request := model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionLogs}
	if status, err := m.Execute(t.Context(), d, request); err != nil || status.Logs == tail {
		t.Fatalf("restore showed an old installer: %q, %v", status.Logs, err)
	}

	e.Installed = true

	if status, err := m.Execute(t.Context(), d, request); err != nil || status.Logs != tail {
		t.Fatalf("restore hid retained output: %q, %v", status.Logs, err)
	}
}

func TestConsoleShowsCompletedInstallerBeforeFirstStart(t *testing.T) {
	m := newTestManager(t.Context(), t.TempDir())
	t.Cleanup(m.Close)

	docker := &startingConsoleDocker{checked: make(chan struct{}, 1), followed: make(chan string, 1)}
	m.Docker = docker
	d := runtimeFixture()

	state, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(m.root(d.ServerID), 0700); err != nil {
		t.Fatal(err)
	}

	for _, attempt := range []struct {
		installed bool
		state     model.OperationState
		output    string
	}{
		{false, model.OperationFailed, "First attempt failed\n"},
		{true, model.OperationSucceeded, "Second attempt installed successfully\n"},
		{true, model.OperationSucceeded, "2026-10-20T18:14:12.123456789Z Installer completed\n"},
	} {
		state.Installed = attempt.installed
		state.Status.Operation = "install"

		state.Status.OperationState = attempt.state
		if err := writeAtomic(filepath.Join(m.root(d.ServerID), "installer.log"), []byte(attempt.output), 0600); err != nil {
			t.Fatal(err)
		}

		var output strings.Builder

		if err := m.StreamConsole(t.Context(), d, func(text string) error { output.WriteString(text); return nil }); err != nil {
			t.Fatal(err)
		}

		if output.String() != attempt.output {
			t.Fatal("console retained the previous attempt", output.String())
		}

		snapshot, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionLogs})
		if err != nil || snapshot.Logs != attempt.output {
			t.Fatalf("console snapshot = %q, %v; want %q", snapshot.Logs, err, attempt.output)
		}
	}
}

type offlineConsoleHost struct {
	dockerHost
	lookupErr error
}

func (h *offlineConsoleHost) ContainerExists(context.Context, string) (bool, error) {
	return false, h.lookupErr
}

func assertRetainedConsole(t *testing.T, m *Manager, d model.Deployment, want string, wantErr error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	snapshot, err := m.Execute(ctx, d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionLogs})
	if !errors.Is(err, wantErr) || snapshot.Logs != want {
		t.Errorf("snapshot = %q, %v; want %q, %v", snapshot.Logs, err, want, wantErr)
	}

	var out strings.Builder

	err = m.StreamConsole(ctx, d, func(text string) error { out.WriteString(text); return nil })
	if !errors.Is(err, wantErr) || out.String() != want {
		t.Errorf("stream = %q, %v; want %q, %v", out.String(), err, want, wantErr)
	}
}

type stalledConsoleHost struct{ dockerHost }

func (stalledConsoleHost) ContainerExists(ctx context.Context, _ string) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}

func TestRetainedConsoleSnapshotDuringStalledLookup(t *testing.T) {
	d := runtimeFixture()
	host := stalledConsoleHost{dockerHost{&fakeDocker{states: make(map[string]string), failInstaller: true}}}
	m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: host})
	t.Cleanup(m.Close)

	if status := awaitOperation(t, m, d, "install", "failed"); status.ErrorCode != model.RuntimeInstallerFailed {
		t.Fatal(status)
	}

	synctest.Test(t, func(t *testing.T) {
		req := model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionLogs}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		snapshot, err := m.Execute(ctx, d, req)
		if err != nil || snapshot.Logs != "password=private-value" {
			t.Fatalf("snapshot = %q, %v", snapshot.Logs, err)
		}

		ctx, cancel = context.WithCancel(t.Context())
		defer cancel()

		timer := time.AfterFunc(time.Second, cancel)
		defer timer.Stop()

		snapshot, err = m.Execute(ctx, d, req)
		if !errors.Is(err, context.Canceled) || snapshot.Logs != "" {
			t.Fatalf("canceled snapshot = %q, %v", snapshot.Logs, err)
		}
	})
}

func TestRetainedConsoleDuringDockerOutage(t *testing.T) {
	outage := errors.New("container lookup unavailable")

	for _, tc := range []struct {
		name       string
		fail       bool
		nextAction string
		want       string
		wantErr    error
	}{
		{"failed installer", true, "", "password=private-value", nil},
		{"backup before first start", false, "backup", "Installed", nil},
		{"running game", false, "start", "", outage},
		{"exited game", false, "stop", "", outage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			d := runtimeFixture()
			host := &offlineConsoleHost{dockerHost{&fakeDocker{states: make(map[string]string), failInstaller: tc.fail}}, outage}
			open := func() *Manager { return NewWithHost(t.Context(), dir, Host{Containers: host}) }
			m := open()

			defer func() { m.Close() }()

			status := awaitOperation(t, m, d, "install", "first")
			if tc.fail && status.ErrorCode != model.RuntimeInstallerFailed || !tc.fail && status.OperationState != model.OperationSucceeded {
				t.Fatalf("install: %+v", status)
			}

			if tc.nextAction == "stop" {
				if s := awaitOperation(t, m, d, "start", "start"); s.Error != "" {
					t.Fatal(s.Error)
				}
			}

			if tc.nextAction != "" {
				if s := awaitOperation(t, m, d, tc.nextAction, tc.nextAction); s.Error != "" {
					t.Fatal(s.Error)
				}
			}

			assertRetainedConsole(t, m, d, tc.want, tc.wantErr)
			m.Close()
			m = open()
			assertRetainedConsole(t, m, d, tc.want, tc.wantErr)

			if tc.fail {
				host.lookupErr = context.Canceled
				assertRetainedConsole(t, m, d, "", context.Canceled)

				host.lookupErr = outage

				if err := os.Remove(filepath.Join(m.root(d.ServerID), "installer.log")); err != nil {
					t.Fatal(err)
				}

				assertRetainedConsole(t, m, d, "", outage)
			}
		})
	}
}

func TestBoundedOutputRetainsFailureAtEnd(t *testing.T) {
	output := &boundedOutput{}
	_, _ = output.Write([]byte(strings.Repeat("package output\n", 10000)))

	_, _ = output.Write([]byte("Fabric installer failed: missing server jar\n"))
	if output.Len() != 65536 || !strings.HasSuffix(output.String(), "Fabric installer failed: missing server jar\n") {
		t.Fatal("installer failure was truncated", output.Len())
	}
}

func TestConsoleProcess(_ *testing.T) {
	if os.Getenv("CAMPFIRE_CONSOLE_HELPER") != "1" {
		return
	}

	_, _ = os.Stdout.WriteString(strings.Repeat("continuous output\n", 20000) + "café 🎮\n")
	_, _ = os.Stderr.WriteString("stderr output\n")

	if os.Getenv("CAMPFIRE_CONSOLE_WAIT") == "1" {
		time.Sleep(30 * time.Second)
	}

	os.Exit(0)
}

func helperConsoleCommand(ctx context.Context, wait bool) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConsoleProcess$")

	cmd.Env = append(os.Environ(), "CAMPFIRE_CONSOLE_HELPER=1")
	if wait {
		cmd.Env = append(cmd.Env, "CAMPFIRE_CONSOLE_WAIT=1")
	}

	return cmd
}

func TestConsoleStreamsBeyondSnapshotLimitAndCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var output strings.Builder

	err := followCommand(ctx, helperConsoleCommand(ctx, false), func(text string) error {
		if len(text) > 8196 || !utf8.ValidString(text) {
			t.Error("invalid output chunk")
		}

		output.WriteString(text)

		return nil
	})
	if err != nil || !strings.Contains(output.String(), "café 🎮\n") || !strings.Contains(output.String(), "stderr output\n") || strings.Count(output.String(), "continuous output\n") != 20000 {
		t.Fatal("output lost", output.Len(), err)
	}

	ctx, stop := context.WithCancel(ctx)
	finished := make(chan error, 1)
	first := make(chan struct{}, 1)

	go func() {
		finished <- followCommand(ctx, helperConsoleCommand(ctx, true), func(string) error {
			select {
			case first <- struct{}{}:
			default:
			}

			return nil
		})
	}()

	select {
	case <-first:
	case <-time.After(time.Second):
		t.Fatal("console did not emit")
	}

	stop()

	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("cancelled console succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel leaked subprocess")
	}

	sentinel := errors.New("consumer stopped")
	if err := followCommand(context.Background(), helperConsoleCommand(context.Background(), true), func(string) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatal("consumer error lost", err)
	}
}
