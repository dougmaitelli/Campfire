package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

func TestPullOutputReachesConsoleBeforePullCompletes(t *testing.T) {
	dir := t.TempDir()

	script := `#!/bin/sh
shift 2 # --host socket
case "$1" in
pull) echo 'layer: Pulling'; while [ ! -f "$PULL_TEST_DIR/release" ]; do sleep 0.02; done; echo 'layer: Pull complete' >&2; touch "$PULL_TEST_DIR/created";;
ps) if [ -f "$PULL_TEST_DIR/created" ]; then echo container-id; fi;;
logs) echo 'installer started';;
*) exit 1;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("PULL_TEST_DIR", dir)
	m := newTestManager(t.Context(), dir)
	t.Cleanup(m.Close)
	m.Docker = Docker{}
	d := runtimeFixture()

	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	e.Status.Busy = true
	e.Status.Operation = "update"

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- m.pullImage(ctx, e, "example/image") }()

	var received strings.Builder

	err = m.StreamConsole(ctx, d, func(text string) error {
		received.WriteString(text)

		if strings.Contains(text, "layer: Pulling") {
			return os.WriteFile(filepath.Join(dir, "release"), nil, 0600)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if got := received.String(); got != "layer: Pulling\nlayer: Pull complete\ninstaller started\n" {
		t.Fatal(got)
	}
}

// The preflight cannot finish until the stream delivers both progress lines.
type preflightConsoleHost struct {
	steamTestHost
	pullErr          error
	advancePull      chan struct{}
	installerStarted chan struct{}
	installerRead    chan struct{}
}

func (h *preflightConsoleHost) PullImage(ctx context.Context, _ string, progress io.Writer) error {
	for _, line := range []string{"Downloading\n", "Verifying\n"} {
		if _, err := io.WriteString(progress, line); err != nil {
			return err
		}

		select {
		case <-h.advancePull:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	_, err := io.WriteString(progress, "Pull finished\n")

	return errors.Join(h.pullErr, err)
}

func (h *preflightConsoleHost) RunInstaller(ctx context.Context, _ InstallerContainerSpec) (string, error) {
	close(h.installerStarted)

	select {
	case <-h.installerRead:
		return "Installed", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (h *preflightConsoleHost) ContainerExists(ctx context.Context, name string) (bool, error) {
	if strings.HasSuffix(name, "-install") {
		select {
		case <-h.installerStarted:
			return true, nil
		default:
			return false, nil
		}
	}

	_, err := h.ContainerStatus(ctx, name)
	if errors.Is(err, ErrContainerNotFound) {
		return false, nil
	}

	return err == nil, err
}

func (h *preflightConsoleHost) Follow(_ context.Context, name string, emit func(string) error) error {
	if strings.HasSuffix(name, "-install") {
		close(h.installerRead)
	}

	return emit(name + " console\n")
}

func TestConsoleFollowsLiveSteamUpdate(t *testing.T) {
	for _, tc := range []struct {
		name       string
		pullErr    error
		wantSuffix string
	}{
		{"successful preflight", nil, "-install"},
		{"failed preflight", errors.New("pull failed"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := readyRuntimeFixture()
			d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 90}
			game := container(d.ServerID)
			host := &preflightConsoleHost{
				steamTestHost: steamTestHost{dockerHost{&fakeDocker{states: map[string]string{game: "running"}}}, true},
				pullErr:       tc.pullErr, advancePull: make(chan struct{}, 1),
				installerStarted: make(chan struct{}), installerRead: make(chan struct{}),
			}
			m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: host})
			t.Cleanup(m.Close)

			e, err := m.load(d.ServerID)
			if err != nil {
				t.Fatal(err)
			}

			e.Installed = true

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			if _, err := m.Execute(ctx, d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionUpdate, OperationID: "update"}); err != nil {
				t.Fatal(err)
			}

			var received strings.Builder

			err = m.StreamConsole(ctx, d, func(text string) error {
				received.WriteString(text)

				if text == "Downloading\n" || text == "Verifying\n" {
					host.advancePull <- struct{}{}
				}

				return nil
			})

			want := "Downloading\nVerifying\nPull finished\n" + game + tc.wantSuffix + " console\n"
			if err != nil || received.String() != want {
				t.Fatalf("console = %q, %v; want %q", received.String(), err, want)
			}

			status := awaitOperation(t, m, d, "status", "")
			if tc.pullErr != nil {
				if status.OperationState != model.OperationFailed || status.State != model.RuntimeStateRunning {
					t.Fatalf("failed preflight did not preserve the running game: %+v", status)
				}
			} else if status.OperationState != model.OperationSucceeded || status.State != model.RuntimeStateStopped {
				t.Fatalf("update did not complete: %+v", status)
			}
		})
	}
}

func TestHostConsoleRetainsOnlyUnreadTail(t *testing.T) {
	var log hostConsoleLog

	_, _ = log.Write([]byte("first"))
	_, offset := log.since(0)
	_, _ = log.Write([]byte(strings.Repeat("x", limits.LogCaptureBytes) + "end"))

	got, end := log.since(offset)
	if len(got) != limits.LogCaptureBytes || !strings.HasSuffix(got, "end") {
		t.Fatal("missing bounded tail")
	}

	if got, _ := log.since(end); got != "" {
		t.Fatal("duplicate output")
	}
}
