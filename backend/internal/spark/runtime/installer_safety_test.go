package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

type unavailableInstaller struct {
	*fakeDocker
	reject string
}

func (d *unavailableInstaller) Run(ctx context.Context, input io.Reader, args ...string) (string, error) {
	if args[0] == d.reject || args[0] == "image" {
		return "", errors.New("unavailable")
	}

	return d.fakeDocker.Run(ctx, input, args...)
}

func TestSteamInstallerPreflightPreservesRunningServer(t *testing.T) {
	prior := steamCMDImage

	steamCMDImage = "test@sha256:" + strings.Repeat("a", 64)
	defer func() { steamCMDImage = prior }()

	d := runtimeFixture()
	d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 7}

	m := newTestManager(t.Context(), t.TempDir())
	defer m.Close()

	if !m.SupportsSteamCMD() {
		t.Skip("requires linux/amd64")
	}

	docker := &unavailableInstaller{&fakeDocker{states: map[string]string{}}, ""}
	m.Docker = docker
	m.Ownership = func(string, string) error { return nil }
	awaitOperation(t, m, d, "install", "first")
	awaitOperation(t, m, d, "start", "start")

	docker.reject = "pull"

	s := awaitOperation(t, m, d, "update", "download")
	if s.OperationState != model.OperationFailed || s.State != model.RuntimeStateRunning || s.UpdateIncomplete {
		t.Fatalf("lost running installation: %+v", s)
	}

	for _, args := range docker.calls {
		if args[0] == "stop" {
			t.Fatal("stopped before image was available")
		}
	}
}

func TestSteamRecoveryFencesUntilDockerConfirmsCleanup(t *testing.T) {
	d := runtimeFixture()

	m := newTestManager(t.Context(), t.TempDir())
	defer m.Close()

	name := container(d.ServerID) + "-install"
	docker := &unavailableInstaller{&fakeDocker{states: map[string]string{name: "running"}}, "rm"}

	m.Docker = docker
	if err := os.MkdirAll(m.root(d.ServerID), 0700); err != nil {
		t.Fatal(err)
	}

	e := &entry{InstallerCleanupPending: true, UpdateIncomplete: true, Status: model.RuntimeStatus{ServerID: d.ServerID, Operation: model.ServerActionRestore, Busy: true, FileSystemBusy: true}}
	if err := m.persist(d.ServerID, e); err != nil {
		t.Fatal(err)
	}

	q := model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus}

	s, err := m.Execute(t.Context(), d, q)
	if err != nil || !s.Busy || !s.FileSystemBusy {
		t.Fatal(s, err)
	}

	if _, err = m.load(d.ServerID); !errors.Is(err, errInstallerRecovery) {
		t.Fatal("admitted filesystem work", err)
	}

	docker.reject = ""

	s, err = m.Execute(t.Context(), d, q)
	if err != nil || s.Busy || s.FileSystemBusy || !s.UpdateIncomplete || s.OperationState != model.OperationInterrupted {
		t.Fatal(s, err)
	}

	if _, exists := docker.states[name]; exists {
		t.Fatal("installer still present")
	}

	logs, err := readInstallerTail(m.root(d.ServerID))
	if err != nil || len(logs) == 0 {
		t.Fatal("lost installer log", err)
	}

	if _, err = m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionInstall, OperationID: "weaker"}); err == nil {
		t.Fatal("allowed ordinary install after recovery")
	}
}

func TestSteamRefreshInvalidatesInFlightPublicBuild(t *testing.T) {
	var m steamMonitor

	now := time.Now()
	for _, id := range []string{"first", "second"} {
		m.observe(id, 7, true, now)
	}

	local := func(id string, _ uint32) uint64 {
		if id == "first" {
			return 102
		}

		return 101
	}
	calls := 0
	lookup := func(context.Context, uint32) (uint64, error) {
		calls++
		if calls == 1 {
			m.invalidate(7)
			return 101, nil
		}

		return 102, nil
	}
	clock := func() time.Time { return now }
	m.sweep(t.Context(), clock, lookup, local)

	if m.observe("first", 7, true, now) {
		t.Fatal("published pre-update result")
	}

	m.sweep(t.Context(), clock, lookup, local)

	if calls != 2 || m.observe("first", 7, true, now) || !m.observe("second", 7, true, now) {
		t.Fatal("did not refresh shared app", calls)
	}
}

func TestInstallerOutputPipeAndSavedLogKeepOnlyTail(t *testing.T) {
	t.Setenv("CAMPFIRE_TAIL_CHILD", "yes")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInstallerOutputChild$")

	var b boundedOutput

	cmd.Stdout = &b
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}

	if b.Len() != limits.LogCaptureBytes || !strings.HasSuffix(b.String(), "END") {
		t.Fatal("incorrect pipe tail", b.Len())
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "installer.log"), []byte(strings.Repeat("x", 2*limits.LogCaptureBytes)+"END"), 0600); err != nil {
		t.Fatal(err)
	}

	data, err := readInstallerTail(dir)
	if err != nil || len(data) != limits.LogCaptureBytes || !strings.HasSuffix(string(data), "END") {
		t.Fatal(len(data), err)
	}
}
func TestInstallerOutputChild(_ *testing.T) {
	if os.Getenv("CAMPFIRE_TAIL_CHILD") == "yes" {
		_, _ = io.WriteString(os.Stdout, strings.Repeat("x", 3*limits.LogCaptureBytes)+"END")

		os.Exit(0)
	}
}
