package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestSteamMonitorChecksRunningServersOncePerApp(t *testing.T) {
	var monitor steamMonitor

	now := time.Now()
	calls := 0
	local := map[string]uint64{"old": 41, "current": 42}
	fail := false
	sweep := func() {
		monitor.sweep(t.Context(), func() time.Time { return now }, func(_ context.Context, app uint32) (uint64, error) {
			calls++

			if app != 7 {
				t.Errorf("unexpected app %d", app)
			}

			if fail {
				return 0, errors.New("offline")
			}

			return 42, nil
		}, func(id string, _ uint32) uint64 { return local[id] })
	}
	flag := func(id string) bool { return monitor.observe(id, 7, true, now) }
	flag("old")
	flag("current")
	flag("unknown")
	monitor.observe("stopped", 8, false, now)
	sweep()

	if calls != 1 || !flag("old") || flag("current") || flag("unknown") {
		t.Fatal("wrong initial flags or lookup count", calls)
	}

	local["old"] = 42
	now = now.Add(time.Minute)

	sweep()

	if calls != 1 || flag("old") {
		t.Fatal("did not clear after local update")
	}

	local["old"] = 41
	now = now.Add(time.Hour)

	flag("old")

	fail = true

	sweep()

	if calls != 2 || flag("old") {
		t.Fatal("failed refresh advertised an update")
	}

	now = now.Add(time.Minute)

	sweep()

	if calls != 2 {
		t.Fatal("no failure backoff")
	}

	now = now.Add(4 * time.Minute)

	flag("old")

	fail = false

	sweep()

	if calls != 3 || !flag("old") {
		t.Fatal("retry did not recover")
	}

	monitor.observe("old", 7, false, now)
	sweep()

	if len(monitor.remote) != 0 {
		t.Fatal("unused app retained")
	}
}

func TestSteamBackoffStartsAtLookupCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var m steamMonitor

		var completed [3]time.Time

		for i, id := range []string{"one", "two", "three"} {
			m.observe(id, uint32(i+1), true, time.Now())
		}

		m.sweep(t.Context(), time.Now, func(_ context.Context, app uint32) (uint64, error) {
			time.Sleep(2 * time.Minute)

			completed[app-1] = time.Now()

			return 0, errors.New("offline")
		}, func(string, uint32) uint64 { return 0 })

		for i, at := range completed {
			app := uint32(i + 1)
			if cached := m.remote[app]; cached == nil || !cached.next.Equal(at.Add(5*time.Minute)) {
				t.Fatalf("app %d: backoff not measured from lookup completion %v: %v", app, at, cached)
			}
		}
	})
}

func TestSteamBuildSources(t *testing.T) {
	text := `Steam log
"7"
{ "depots" { "branches" { "beta" { "buildid" "99" } "public" { "buildid" "42" } } } }`
	if steamValue(text, "7", "depots", "branches", "public", "buildid") != "42" || steamValue(text, "8", "depots", "branches", "public", "buildid") != "" {
		t.Fatal("selected wrong public build")
	}

	m := &Manager{Directory: t.TempDir()}
	vol, _ := m.volume("test")

	dir := filepath.Join(vol, "steamapps")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "appmanifest_7.acf")

	content := []byte("\"AppState\"\n{\"appid\" \"7\" \"TargetBuildID\" \"99\" \"buildid\" \"41\"}")
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}

	if m.installedSteamBuild("test", 7) != 41 {
		t.Fatal("wrong installed build")
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	outside := filepath.Join(t.TempDir(), "manifest")
	if err := os.WriteFile(outside, content, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}

	if m.installedSteamBuild("test", 7) != 0 {
		t.Fatal("followed external manifest")
	}
}
