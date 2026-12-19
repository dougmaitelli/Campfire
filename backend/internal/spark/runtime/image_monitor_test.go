package runtime

import (
	"context"
	"errors"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

func TestRegistryImageWithoutInspector(t *testing.T) {
	m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: newRuntimeImageHost()})
	t.Cleanup(m.Close)

	if _, err := m.registryImage(t.Context(), "alpine:latest"); !errors.Is(err, errImageMetadata) {
		t.Fatalf("expected unavailable registry metadata, got %v", err)
	}
}

type registryTestHost struct {
	*runtimeImageHost
	checks []string
}

func (h *registryTestHost) RegistryImage(_ context.Context, ref string) (RegistryImage, error) {
	h.checks = append(h.checks, ref)
	return RegistryImage{ID: h.remote}, nil
}

func TestRuntimeImageNoticesUseServerSelectionAndShareTag(t *testing.T) {
	h := &registryTestHost{runtimeImageHost: newRuntimeImageHost()}
	m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: h})
	t.Cleanup(m.Close)

	d := runtimeFixture()
	d.Ember.Installer = nil
	ref := d.Configuration.Image

	h.remote = refreshedImageID
	for _, item := range []struct {
		server, image, id string
		running           bool
	}{
		{"old", ref, fixtureImageID, true},
		{"current", ref, refreshedImageID, false},
		{"alias", "docker.io/library/" + ref, fixtureImageID, false},
		{"stopped", ref, fixtureImageID, false},
		{"pinned", "alpine@" + fixtureImageID, fixtureImageID, true},
		{"pending", "other:latest", fixtureImageID, true},
		{"missing", ref, "", false},
	} {
		e, err := m.load(item.server)
		if err != nil {
			t.Fatal(err)
		}

		e.Installed = true
		e.selectImage(item.image, item.id)

		if item.running {
			h.docker.states[container(item.server)] = "running"
		}
	}

	flag := func(server string) bool {
		t.Helper()

		target := d

		target.ServerID = server
		if server == "alias" {
			target.Configuration.Image = "docker.io/library/" + ref
		}

		if server == "pinned" {
			target.Configuration.Image = "alpine@" + fixtureImageID
		}

		if server == "pending" {
			target.Configuration.Image = "new:latest"
		}

		s, err := m.Execute(t.Context(), target, model.RuntimeRequest{ServerID: server, Action: model.ServerActionStatus})
		if err != nil {
			t.Fatal(err)
		}

		return s.RuntimeUpdateAvailable
	}
	for _, id := range []string{"old", "current", "alias", "stopped", "pinned", "pending", "missing", "fresh"} {
		if flag(id) {
			t.Fatalf("unverified notice for %s", id)
		}
	}

	if len(h.checks) != 0 {
		t.Fatal("status request queried registry")
	}

	m.images.sweep(t.Context(), time.Now, m.registryImage, nil)

	if !flag("old") || !flag("alias") || !flag("stopped") || flag("current") || flag("pinned") || flag("pending") || flag("missing") || flag("fresh") {
		t.Fatal("notice did not match the individual server selection")
	}

	if !slices.Equal(h.checks, []string{ref}) || len(h.pulled) != 0 || h.stops != 0 || len(h.created) != 0 {
		t.Fatal("checks pulled, interrupted servers or queried redundant tags", h.checks, h.pulled, h.stops, h.created)
	}

	d.ServerID = "stopped"
	runtimeAction(t, m, d, "update_runtime", "refresh")

	if flag("stopped") || !flag("old") || flag("current") || len(h.checks) != 1 {
		t.Fatal("pull did not refresh shared metadata independently of each selection")
	}
}

type powerNoticeHost struct {
	*registryTestHost
	allowStop chan struct{}
}

func (h *powerNoticeHost) StopContainer(ctx context.Context, stop ContainerStop) error {
	select {
	case <-h.allowStop:
		return h.registryTestHost.StopContainer(ctx, stop)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (*powerNoticeHost) SupportsSteamCMD() bool { return true }

func (*powerNoticeHost) PlatformImage(_ context.Context, id string) (RegistryImage, error) {
	return RegistryImage{ID: id}, nil
}

func TestPowerActionsKeepUpdateNoticesUntilObserved(t *testing.T) {
	h := &powerNoticeHost{&registryTestHost{runtimeImageHost: newRuntimeImageHost()}, make(chan struct{})}
	m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: h})
	t.Cleanup(m.Close)

	d := readyRuntimeFixture()
	d.Ember.Installer = nil
	runtimeAction(t, m, d, "install", "install")
	runtimeAction(t, m, d, "start", "start")

	d.Configuration.MemoryMB++
	d.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 7}

	poll := model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus}
	if _, err := m.Execute(t.Context(), d, poll); err != nil {
		t.Fatal(err)
	}

	m.images.publish(ImageKey(d.Configuration.Image), RegistryImage{ID: refreshedImageID}, time.Now())
	m.images.sweep(t.Context(), time.Now, m.registryImage, m.installedRuntimeImage)
	m.steam.publish(7, 42, time.Now())
	m.steam.sweep(t.Context(), time.Now, m.publicSteamBuild, func(string, uint32) uint64 { return 41 })

	check := func(request model.RuntimeRequest, busy bool) {
		t.Helper()

		s, err := m.Execute(t.Context(), d, request)
		if err != nil || s.Busy != busy || !s.RuntimeUpdateAvailable || !s.GameUpdateAvailable || !s.RestartRequired {
			t.Fatal("lost pending changes", s, err)
		}
	}
	check(poll, false)

	stop := model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStop, OperationID: "stop"}
	check(stop, true)
	check(poll, true)
	close(h.allowStop)

	stopped := awaitRequest(t, m, d, poll)
	if stopped.State != model.RuntimeStateStopped || !stopped.RuntimeUpdateAvailable || stopped.GameUpdateAvailable || stopped.RestartRequired {
		t.Fatal("stopped server should keep only the image notice", stopped)
	}

	replayed, err := m.Execute(t.Context(), d, stop)
	if err != nil || replayed.OperationState != model.OperationSucceeded || !replayed.RuntimeUpdateAvailable || replayed.GameUpdateAvailable || replayed.RestartRequired {
		t.Fatal("replaying a completed stop should keep only the image notice", replayed, err)
	}

	for _, action := range []model.ServerAction{model.ServerActionStart, model.ServerActionRestart, model.ServerActionKill} {
		request := model.RuntimeRequest{ServerID: d.ServerID, Action: action, OperationID: "power-" + string(action)}
		if queued, err := m.Execute(t.Context(), d, request); err != nil || !queued.RuntimeUpdateAvailable {
			t.Fatal("action dropped image notice", action, queued, err)
		}

		if done := awaitRequest(t, m, d, poll); done.OperationState != model.OperationSucceeded || !done.RuntimeUpdateAvailable {
			t.Fatal("power action lost image notice", action, done)
		}

		if replay, err := m.Execute(t.Context(), d, request); err != nil || replay.OperationState != model.OperationSucceeded || !replay.RuntimeUpdateAvailable {
			t.Fatal("replayed power action lost image notice", action, replay, err)
		}
	}

	m.images.publish(ImageKey(d.Configuration.Image), RegistryImage{ID: fixtureImageID}, time.Now())

	if s, err := m.Execute(t.Context(), d, poll); err != nil || s.RuntimeUpdateAvailable {
		t.Fatal("confirmed matching image did not clear notice", s, err)
	}
}

type platformTestHost struct {
	*runtimeImageHost
	images map[string]RegistryImage
}

func (h *platformTestHost) PlatformImage(_ context.Context, id string) (RegistryImage, error) {
	image, ok := h.images[id]
	if !ok {
		return RegistryImage{}, errImageMetadata
	}

	return image, nil
}

func TestRunningRuntimeUpdateRequiresPlatformChange(t *testing.T) {
	old := RegistryImage{ID: fixtureImageID, manifest: fixtureImageID}
	next := RegistryImage{ID: refreshedImageID, manifest: refreshedImageID}

	classic := RegistryImage{ID: refreshedImageID, config: refreshedImageID}
	for _, tc := range []struct {
		name              string
		previous, current RegistryImage
		result            model.RuntimeUpdateResult
	}{
		{"old inspection failed", RegistryImage{}, next, ""},
		{"new inspection failed", old, RegistryImage{}, ""},
		{"incomparable stores", old, classic, ""},
		{"unchanged native manifest", old, RegistryImage{ID: refreshedImageID, manifest: fixtureImageID}, model.RuntimeUpdateUnchanged},
		{"changed native manifest", old, next, model.RuntimeUpdateUpdated},
		{"changed classic config", RegistryImage{ID: fixtureImageID, config: fixtureImageID}, classic, model.RuntimeUpdateUpdated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &platformTestHost{newRuntimeImageHost(), map[string]RegistryImage{
				tc.previous.ID: tc.previous, tc.current.ID: tc.current,
			}}
			m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: h})
			t.Cleanup(m.Close)

			d := readyRuntimeFixture()
			d.Ember.Installer = nil
			runtimeAction(t, m, d, "install", "install")
			runtimeAction(t, m, d, "start", "start")

			h.remote = refreshedImageID
			s := awaitOperation(t, m, d, "update_runtime", "refresh")

			wantOp := model.OperationSucceeded
			if tc.result == "" {
				wantOp = model.OperationFailed
			}

			if s.OperationState != wantOp || s.State != model.RuntimeStateRunning || s.RuntimeUpdateResult != tc.result {
				t.Fatalf("unexpected runtime update: %+v", s)
			}

			if tc.result == model.RuntimeUpdateUpdated {
				if h.stops != 1 || !slices.Equal(h.created, []string{fixtureImageID, refreshedImageID}) {
					t.Fatal("did not switch to changed platform image", h.stops, h.created)
				}
			} else if h.stops != 0 || !slices.Equal(h.created, []string{fixtureImageID}) {
				t.Fatal("interrupted game without a proven change", h.stops, h.created)
			}
		})
	}
}

func TestRuntimeImageCheckCacheAndPullFence(t *testing.T) {
	var monitor updateMonitor[string, RegistryImage]

	now := time.Unix(1, 0)

	const ref = "game:latest"

	observe := func() RegistryImage {
		_, remote := monitor.track("game", ref, true, now)
		return remote
	}
	calls := 0
	lookup := func(context.Context, string) (RegistryImage, error) {
		calls++
		switch calls {
		case 1:
			return RegistryImage{config: refreshedImageID}, nil
		case 2:
			return RegistryImage{}, errors.New("offline")
		default:
			monitor.publish(ref, RegistryImage{ID: refreshedImageID}, now)
			return RegistryImage{ID: fixtureImageID}, nil
		}
	}

	sweep := func(after time.Duration) RegistryImage {
		now = now.Add(after)

		observe()
		monitor.sweep(t.Context(), func() time.Time { return now }, lookup, nil)

		return observe()
	}
	if sweep(0).config != refreshedImageID || sweep(59*time.Minute).config != refreshedImageID || calls != 1 {
		t.Fatal("hourly check repeated or lost", calls)
	}

	if sweep(time.Minute) != (RegistryImage{}) || sweep(4*time.Minute) != (RegistryImage{}) || calls != 2 {
		t.Fatal("failed check advertised stale update or ignored backoff", calls)
	}

	if sweep(time.Minute).ID != refreshedImageID || calls != 3 {
		t.Fatal("late registry result superseded successful pull", calls)
	}
}

func TestDockerRegistryCheckUsesImmutableLocalReference(t *testing.T) {
	for _, tc := range []struct{ ref, repository string }{
		{"alpine", "alpine"},
		{"localhost:5000/path/game:edge", "localhost:5000/path/game"},
		{"localhost:5000/path/game", "localhost:5000/path/game"},
	} {
		client := &http.Client{Transport: metricRoundTripper(func(r *http.Request) (*http.Response, error) {
			if r.Method == "GET" && r.URL.Path == "/images/"+fixtureImageID+"/json" && r.URL.Query().Get("manifests") == "true" {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"Id":"` + fixtureImageID + `"}`))}, nil
			}

			if r.Method != "GET" || r.URL.Path != "/distribution/"+tc.ref+"/json" || r.URL.RawQuery != "" {
				t.Fatal("unexpected Docker request", r.URL)
			}

			body := `{"Descriptor":{"digest":"` + refreshedImageID + `"}}`

			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		docker := &fakeDocker{}

		id, err := resolveRegistryImage(t.Context(), client, dockerHost{docker}, tc.ref)
		if err != nil || id.config != fixtureImageID || len(docker.calls) != 1 || !slices.Equal(docker.calls[0], []string{"image", "inspect", "--format", "{{.Id}}", tc.repository + "@" + refreshedImageID}) {
			t.Fatal("compared manifest digest directly with image ID or mutated Docker", id, err, docker.calls)
		}
	}
}

func TestRegistryIndexChangesOnlyOnNativePlatform(t *testing.T) {
	native := `{"Descriptor":{"digest":"` + fixtureImageID + `","platform":{"os":"` + runtime.GOOS + `","architecture":"` + runtime.GOARCH + `"}},"OCIManifest":{"config":{"digest":"` + refreshedImageID + `"}}}`
	other := `{"Descriptor":{"digest":"` + refreshedImageID + `","platform":{"os":"other","architecture":"other"}}}`

	remote, err := platformManifest([]byte("["+other+","+native+"]"), refreshedImageID)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		local   RegistryImage
		changed bool
	}{
		{RegistryImage{ID: refreshedImageID, manifest: fixtureImageID}, false},
		{RegistryImage{ID: refreshedImageID, config: refreshedImageID}, false},
		{RegistryImage{ID: refreshedImageID, manifest: refreshedImageID}, true},
		{RegistryImage{ID: fixtureImageID, config: fixtureImageID}, true},
		{RegistryImage{ID: fixtureImageID}, false},
	} {
		if tc.local.different(remote) != tc.changed {
			t.Errorf("wrong platform comparison for %+v and %+v", tc.local, remote)
		}
	}

	missingDigest := strings.Replace(native, fixtureImageID, "", 1)
	for _, input := range []string{"[" + other + "]", "[" + native + "," + native + "]", "[" + missingDigest + "," + native + "]", `{}`, native[:len(native)-1]} {
		if _, err := platformManifest([]byte(input), fixtureImageID); err == nil {
			t.Errorf("trusted unverified manifest: %s", input)
		}
	}
}

func TestDockerRegistryCheckRejectsUnknownMetadata(t *testing.T) {
	for _, code := range []int{200, 401, 404, 500} {
		client := &http.Client{Transport: metricRoundTripper(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(`{"Descriptor":{"digest":"invalid"}}`))}, nil
		})}

		docker := &fakeDocker{}
		if _, err := resolveRegistryImage(t.Context(), client, dockerHost{docker}, "game:latest"); err == nil || len(docker.calls) != 0 {
			t.Fatal("unverified image considered available", code)
		}
	}
}
