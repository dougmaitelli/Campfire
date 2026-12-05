package runtime

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

func TestSteamCMDManualUpdate(t *testing.T) {
	for _, platform := range []string{"", "windows"} {
		t.Run("platform="+platform, func(t *testing.T) { testSteamCMDManualUpdate(t, platform) })
	}
}

func testSteamCMDManualUpdate(t *testing.T, platform string) {
	t.Helper()

	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("linux/amd64 installer")
	}

	prior := steamCMDImage
	defer func() { steamCMDImage = prior }()

	steamCMDImage = "ghcr.io/dougmaitelli/campfire-steamcmd@sha256:" + strings.Repeat("a", 64)
	d := runtimeFixture()
	d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 896660, Platform: platform}

	m := newTestManager(context.Background(), t.TempDir())
	defer m.Close()

	docker := &fakeDocker{states: map[string]string{}}
	m.Docker = docker
	m.Ownership = func(string, string) error { return nil }
	run := func(action, id string) model.RuntimeStatus {
		t.Helper()

		s := awaitOperation(t, m, d, action, id)
		if s.Error != "" {
			t.Fatal(s)
		}

		return s
	}
	run("install", "first")
	run("start", "start")
	run("restart", "restart")

	world := filepath.Join(m.root(d.ServerID), "data", "world")
	if err := os.WriteFile(world, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}

	if s := run("update", "manual"); s.State != "stopped" || !s.SteamCMD {
		t.Fatal(s)
	}

	tail := []string{steamCMDImage, "896660"}
	if platform != "" {
		tail = append(tail, platform)
	}

	runs := 0

	for _, args := range docker.calls {
		if args[0] == "run" {
			runs++

			if !slices.Equal(args[len(args)-len(tail):], tail) || slices.Contains(args, "--env") || slices.Contains(args, "--entrypoint") {
				t.Fatal(args)
			}
		}
	}

	if runs != 2 {
		t.Fatal("expected installer only on install and update", runs)
	}

	docker.failInstaller = true

	if s := awaitOperation(t, m, d, "update", "failed"); s.Error == "" || !s.UpdateIncomplete {
		t.Fatal("failed download reported as successful")
	}

	if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStart, OperationID: "unsafe"}); err == nil {
		t.Fatal("started partially updated game")
	}

	if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionInstall, OperationID: "wrong-intent"}); err == nil {
		t.Fatal("ordinary install accepted after failed update")
	}

	docker.failInstaller = false

	if run("update", "retry").UpdateIncomplete {
		t.Fatal("retry did not clear update fence")
	}

	if contents, err := os.ReadFile(world); err != nil || string(contents) != "saved" {
		t.Fatal("lost world", err)
	}

	run("start", "again")

	steamCMDImage = ""

	if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionUpdate, OperationID: "unsupported"}); err == nil {
		t.Fatal("unsupported update accepted")
	}

	if docker.states[container(d.ServerID)] != "running" {
		t.Fatal("stopped before checking support")
	}
}
