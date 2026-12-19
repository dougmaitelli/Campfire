package runtime

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"campfire/internal/shared/model"
)

func TestLifecycleImagePullPolicy(t *testing.T) {
	for _, kind := range []string{"script", "shared", "none", "steamcmd"} {
		t.Run(kind, func(t *testing.T) {
			d := readyRuntimeFixture()
			m := newTestManager(t.Context(), t.TempDir())
			t.Cleanup(m.Close)

			docker := &fakeDocker{states: map[string]string{}}
			m.Docker = docker
			m.Ownership = func(string, string) error { return nil }
			images := []string{d.Configuration.Image}

			switch kind {
			case "script":
				d.Ember.Installer.Image = "installer:test"
				images = append(images, d.Ember.Installer.Image)
			case "none":
				d.Ember.Installer = nil
			case "steamcmd":
				if !m.SupportsSteamCMD() {
					t.Skip("linux/amd64 installer")
				}

				d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 896660}

				images = append(images, steamCMDImage)
			}

			check := func(action string, want []string) {
				t.Helper()
				docker.mu.Lock()
				docker.calls = nil
				docker.mu.Unlock()

				if s := awaitOperation(t, m, d, action, action); s.Error != "" {
					t.Fatal(s.Error)
				}

				docker.mu.Lock()
				defer docker.mu.Unlock()

				var got []string

				for _, call := range docker.calls {
					switch call[0] {
					case "pull":
						got = append(got, call[1])
					case "create":
						if !slices.Contains(call, "--pull=never") {
							t.Fatalf("%s: implicit runtime pull allowed", action)
						}
					}
				}

				if !slices.Equal(got, want) {
					t.Fatalf("%s: pulled %v, want %v", action, got, want)
				}
			}
			check("install", images)
			check("start", nil)
			check("restart", nil)
			check("stop", nil)
			check("reinstall", images)

			if kind == "steamcmd" {
				check("update", []string{steamCMDImage})
			}
		})
	}
}

func TestCleanReinstallDeletesGameFilesAndKeepsBackups(t *testing.T) {
	d := runtimeFixture()
	m := newTestManager(context.Background(), t.TempDir())
	m.Docker = &fakeDocker{states: make(map[string]string)}
	m.Ownership = func(string, string) error { return nil }
	t.Cleanup(m.Close)

	if status := awaitOperation(t, m, d, "install", "initial"); status.Error != "" {
		t.Fatal(status.Error)
	}

	volume := filepath.Join(m.Directory, d.ServerID, "data")

	backups := filepath.Join(m.Directory, d.ServerID, "backups")
	if err := os.MkdirAll(backups, 0700); err != nil {
		t.Fatal(err)
	}

	backup := filepath.Join(backups, "retained.tar.gz")

	world := filepath.Join(volume, "world.bin")
	for _, name := range []string{world, backup} {
		if err := os.WriteFile(name, []byte("retained"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Deleting a symlink in the game directory must not follow it into backups.
	if err := os.Symlink(backups, filepath.Join(volume, "linked-backups")); err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(world, 1<<20+1); err != nil {
		t.Fatal(err)
	}

	request := model.RuntimeRequest{ServerID: d.ServerID, Action: "reinstall", Content: "clean", OperationID: "clean"}
	if status := awaitOperation(t, m, d, "start", "start"); status.Error != "" {
		t.Fatal(status.Error)
	}

	if _, err := m.Execute(context.Background(), d, request); err == nil {
		t.Fatal("accepted clean install against running server")
	}

	if _, err := os.Stat(world); err != nil {
		t.Fatal("rejected request removed game files", err)
	}

	if status := awaitOperation(t, m, d, "stop", "stop"); status.Error != "" {
		t.Fatal(status.Error)
	}

	d.Configuration.DiskMB = 1 // Old game files need not fit a clean install.

	locked := filepath.Join(volume, "locked")
	if err := os.Mkdir(locked, 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(locked, "save"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}

	before, err := os.Stat(volume)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = os.Chmod(volume, 0700)
		_ = os.Chmod(locked, 0700)
	})

	for _, path := range []string{locked, volume} {
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
	}

	if status := awaitRequest(t, m, d, request); status.Error != "" || status.State != "stopped" {
		t.Fatal(status)
	}

	after, err := os.Stat(volume)
	if err != nil || !os.SameFile(before, after) || after.Mode().Perm()&0700 != 0700 {
		t.Fatalf("clean reinstall did not retain a usable quota root: %v, %v", after, err)
	}

	if _, err := os.Stat(locked); !os.IsNotExist(err) {
		t.Fatalf("clean reinstall retained a restricted directory: %v", err)
	}

	if _, err := os.Stat(world); !os.IsNotExist(err) {
		t.Fatal("clean install retained world", err)
	}

	if data, err := os.ReadFile(backup); err != nil || string(data) != "retained" {
		t.Fatal("clean install changed backup", err)
	}

	request.Content = "invalid"

	request.OperationID = "invalid"
	if _, err := m.Execute(context.Background(), d, request); err == nil {
		t.Fatal("accepted invalid reinstall mode")
	}
}

func TestSteamUpdateRefusesNativeShrinkBeforeStoppingGame(t *testing.T) {
	d := readyRuntimeFixture()
	d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 896660}
	d.Configuration.DiskMB = 16
	m := newTestManager(t.Context(), t.TempDir())
	t.Cleanup(m.Close)

	if !m.SupportsSteamCMD() {
		t.Skip("linux/amd64 installer")
	}

	quota := &accountingQuota{DiskQuota: &pendingQuota{}, bytes: 2 << 20}
	m.Quota = quota
	m.Docker = &fakeDocker{states: make(map[string]string)}
	m.Ownership = func(string, string) error { return nil }

	if s := awaitOperation(t, m, d, "install", "install"); s.OperationState != model.OperationSucceeded {
		t.Fatal(s)
	}

	s := awaitOperation(t, m, d, "start", "start")
	if s.State != model.RuntimeStateRunning || s.ActiveRevision == "" {
		t.Fatal(s)
	}

	d.Configuration.DiskMB = 1

	failed := awaitOperation(t, m, d, "update", "shrink")
	if failed.OperationState != model.OperationFailed || failed.State != model.RuntimeStateRunning || failed.ActiveRevision != s.ActiveRevision || failed.UpdateIncomplete || failed.VerifiedDiskMB == nil || *failed.VerifiedDiskMB != 16 {
		t.Fatalf("oversized native charge should preserve running game and quota: %+v", failed)
	}
}

func TestMaintenanceCannotReplaceFirstInstallation(t *testing.T) {
	d := runtimeFixture()
	m := newTestManager(t.Context(), t.TempDir())
	t.Cleanup(m.Close)
	m.Docker = &fakeDocker{states: make(map[string]string), failInstaller: true}
	m.Ownership = func(string, string) error { return nil }

	rejectMaintenance := func() {
		t.Helper()

		for _, action := range []model.ServerAction{model.ServerActionUpdate, model.ServerActionReinstall} {
			request := model.RuntimeRequest{ServerID: d.ServerID, Action: action, OperationID: string(action)}
			if _, err := m.Execute(t.Context(), d, request); err == nil {
				t.Fatalf("%s accepted on a never-installed server", action)
			}
		}
	}
	rejectMaintenance()

	if status := awaitOperation(t, m, d, "install", "initial"); status.OperationState != model.OperationFailed || status.State != model.RuntimeStateNotInstalled {
		t.Fatal(status)
	}

	rejectMaintenance()
}
func TestUpdateAndReinstallPreserveFilesAndFenceFailedInstall(t *testing.T) {
	d := runtimeFixture()
	docker := &fakeDocker{states: make(map[string]string)}
	directory := t.TempDir()
	m := newTestManager(context.Background(), directory)
	m.Docker = docker
	m.Ownership = func(string, string) error { return nil }
	t.Cleanup(m.Close)

	if status := awaitOperation(t, m, d, "install", "initial"); status.Error != "" {
		t.Fatal(status.Error)
	}

	world := filepath.Join(directory, d.ServerID, "data", "world.bin")

	backups := filepath.Join(directory, d.ServerID, "backups")
	if err := os.MkdirAll(backups, 0700); err != nil {
		t.Fatal(err)
	}

	backup := filepath.Join(backups, "retained.tar.gz")
	for _, name := range []string{world, backup} {
		if err := os.WriteFile(name, []byte("retained game data"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	if status := awaitOperation(t, m, d, "start", "running"); status.Error != "" {
		t.Fatal(status.Error)
	}

	for _, action := range []string{"update", "reinstall"} {
		if _, err := m.Execute(context.Background(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerAction(action), OperationID: action + "-running"}); err == nil {
			t.Fatal("accepted installer against running game")
		}
	}

	if status := awaitOperation(t, m, d, "stop", "stop"); status.Error != "" {
		t.Fatal(status.Error)
	}

	for _, action := range []string{"update", "reinstall"} {
		docker.mu.Lock()
		docker.calls = nil
		docker.mu.Unlock()

		if status := awaitOperation(t, m, d, action, action); status.Error != "" || status.State != "stopped" {
			t.Fatal(status)
		}

		docker.mu.Lock()

		var pulls, installers int

		for _, call := range docker.calls {
			if call[0] == "pull" {
				pulls++
			}

			if call[0] == "run" {
				installers++
			}
		}
		docker.mu.Unlock()

		if pulls == 0 || installers != 1 {
			t.Fatalf("%s: pulls=%d installers=%d", action, pulls, installers)
		}

		for _, name := range []string{world, backup} {
			data, err := os.ReadFile(name)
			if err != nil || string(data) != "retained game data" {
				t.Fatal("existing data changed", name, err)
			}
		}
	}

	docker.mu.Lock()
	docker.failInstaller = true
	docker.mu.Unlock()

	if status := awaitOperation(t, m, d, "reinstall", "failed"); status.Error == "" {
		t.Fatal("installer failure hidden")
	}

	m.Close()
	m = newTestManager(context.Background(), directory)
	m.Docker = docker
	m.Ownership = func(string, string) error { return nil }
	t.Cleanup(m.Close)

	if _, err := m.Execute(context.Background(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: "start", OperationID: "unsafe-start"}); err == nil {
		t.Fatal("failed reinstall could be started after restart")
	}

	if data, err := os.ReadFile(world); err != nil || string(data) != "retained game data" {
		t.Fatal("failure lost world", err)
	}

	docker.mu.Lock()
	docker.failInstaller = false
	docker.mu.Unlock()

	if status := awaitOperation(t, m, d, "reinstall", "retry"); status.Error != "" {
		t.Fatal(status.Error)
	}

	if status := awaitOperation(t, m, d, "start", "start-after-retry"); status.Error != "" {
		t.Fatal(status.Error)
	}
}
