package runtime

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"campfire/internal/shared/model"
)

func TestStartWithoutOwnershipCanLeaveGameFileUnreadable(t *testing.T) {
	m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: dockerHost{&fakeDocker{states: make(map[string]string)}}})
	t.Cleanup(m.Close)

	d := runtimeFixture()
	if status := awaitOperation(t, m, d, "install", "isolated-install"); status.OperationState != model.OperationSucceeded {
		t.Fatalf("install: %+v", status)
	}

	private := filepath.Join(m.Directory, d.ServerID, "data", "private")
	if err := os.WriteFile(private, []byte("private"), 0000); err != nil {
		t.Fatal(err)
	}

	if status := awaitOperation(t, m, d, "start", "isolated-start"); status.OperationState != model.OperationSucceeded || status.State != model.RuntimeStateRunning {
		t.Fatalf("start with unreadable unrelated file: %+v", status)
	}

	if info, err := os.Stat(private); err != nil || info.Mode().Perm() != 0000 {
		t.Fatalf("start changed private file permissions: %v, %v", info, err)
	}
}

type steamTestHost struct {
	dockerHost
	supported bool
}

func (h steamTestHost) SupportsSteamCMD() bool { return h.supported }

func TestSteamCMDInstallationUsesHostSupport(t *testing.T) {
	for _, supported := range []bool{false, true} {
		t.Run(strconv.FormatBool(supported), func(t *testing.T) {
			host := steamTestHost{dockerHost{&fakeDocker{states: make(map[string]string)}}, supported}
			m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: host})
			t.Cleanup(m.Close)

			d := runtimeFixture()

			d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 896660}
			if !supported {
				if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionInstall, OperationID: "install"}); err == nil {
					t.Fatal("accepted SteamCMD installation on an unsupported host")
				}

				return
			}

			status := awaitOperation(t, m, d, "install", "install")
			if status.OperationState != model.OperationSucceeded || !status.SteamCMD {
				t.Fatalf("supported host did not install the Steam game: %+v", status)
			}
		})
	}
}

func TestNewWithHostKeepsWorkOnInjectedHost(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "runtime")
	m := NewWithHost(t.Context(), directory, Host{Containers: dockerHost{&fakeDocker{states: make(map[string]string)}}})
	t.Cleanup(m.Close)

	// A real quota preflight provisions the runtime directory, and a Docker
	// namespace preflight asks for daemon info. Neither belongs to this host.
	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("construction touched unprovisioned storage: %v", err)
	}

	if err := m.ConfigureDocker(t.Context()); err != nil {
		t.Fatal(err)
	}

	d := runtimeFixture()
	d.Ember.User = strconv.Itoa(os.Geteuid()+1) + ":42"

	status := awaitOperation(t, m, d, "install", "isolated-install")
	if status.OperationState != model.OperationSucceeded || status.DiskQuotaEnforced {
		t.Fatalf("isolated install: %+v", status)
	}

	info, err := os.Stat(filepath.Join(directory, d.ServerID, "data"))
	if err != nil {
		t.Fatal(err)
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("cannot determine game directory owner from %T", info.Sys())
	}

	if stat.Uid != uint32(os.Geteuid()) {
		t.Fatalf("game directory chowned to %d", stat.Uid)
	}

	var hits atomic.Int32

	storage := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer storage.Close()

	status = awaitBackup(t, m, d, model.RuntimeRequest{Action: model.ServerActionRestore, OperationID: "isolated-restore", Content: "remote.tar.gz", BackupSource: &model.BackupSource{URL: storage.URL, Size: 1, Digest: strings.Repeat("0", 64)}})
	if status.OperationState != model.OperationFailed || hits.Load() != 0 {
		t.Fatalf("off-host restore reached external storage: %+v; requests=%d", status, hits.Load())
	}
}
