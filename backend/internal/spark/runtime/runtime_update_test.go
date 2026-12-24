package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"campfire/internal/shared/model"
)

var refreshedImageID = "sha256:" + strings.Repeat("b", 64)

type runtimeImageHost struct {
	dockerHost
	docker                   *fakeDocker
	local, remote            string
	containers               map[string]string
	created, removed, pulled []string
	failImage                string
	pullErr, lookupErr       error
	legacyRef                string
	inspectionFailures       int
	stops                    int
}

func newRuntimeImageHost() *runtimeImageHost {
	docker := &fakeDocker{states: map[string]string{}}

	return &runtimeImageHost{
		dockerHost: dockerHost{docker}, docker: docker,
		local: fixtureImageID, remote: fixtureImageID, containers: map[string]string{},
	}
}

func (h *runtimeImageHost) LookupImage(_ context.Context, ref string) (string, bool, error) {
	if dockerImageID.MatchString(ref) {
		return ref, true, nil
	}

	return h.local, h.local != "", h.lookupErr
}

func (h *runtimeImageHost) PullImage(_ context.Context, ref string, _ io.Writer) error {
	h.pulled = append(h.pulled, ref)
	if h.pullErr == nil {
		h.local = h.remote
	}

	return h.pullErr
}

func (h *runtimeImageHost) CreateGame(ctx context.Context, spec GameContainerSpec) error {
	h.created = append(h.created, spec.ImageID)
	if !dockerImageID.MatchString(spec.ImageID) || spec.ImageID == h.failImage {
		return errors.New("cannot create game")
	}

	h.containers[container(spec.Deployment.ServerID)] = spec.ImageID

	return h.dockerHost.CreateGame(ctx, spec)
}

func (h *runtimeImageHost) LegacyContainerImage(ctx context.Context, name, ref string) (string, string, error) {
	if h.legacyRef != "" {
		ref = h.legacyRef
	}

	id, err := h.ContainerImageID(ctx, name)

	return ref, id, err
}

func (h *runtimeImageHost) ContainerImageID(_ context.Context, name string) (string, error) {
	if h.inspectionFailures > 0 {
		h.inspectionFailures--
		return "", errors.New("Docker unavailable")
	}

	if id := h.containers[name]; id != "" {
		return id, nil
	}

	return "", ErrContainerNotFound
}

func (h *runtimeImageHost) StopContainer(ctx context.Context, stop ContainerStop) error {
	h.stops++
	return h.dockerHost.StopContainer(ctx, stop)
}

func (h *runtimeImageHost) RemoveImage(_ context.Context, id string) error {
	h.removed = append(h.removed, id)
	return nil
}

func runtimeImageManager(t *testing.T, root string, h *runtimeImageHost) *Manager {
	t.Helper()
	m := NewWithHost(t.Context(), root, Host{Containers: h})
	t.Cleanup(m.Close)

	return m
}

func runtimeAction(t *testing.T, m *Manager, d model.Deployment, action, op string) model.RuntimeStatus {
	t.Helper()

	s := awaitOperation(t, m, d, action, op)
	if s.OperationState != model.OperationSucceeded {
		t.Fatalf("%s: %+v", op, s)
	}

	return s
}

func TestRuntimeUpdateRejectsStartingGameBeforePull(t *testing.T) {
	h := newRuntimeImageHost()
	m := runtimeImageManager(t, t.TempDir(), h)
	d := runtimeFixture()
	runtimeAction(t, m, d, "install", "install")

	started := runtimeAction(t, m, d, "start", "start")
	if started.State != model.RuntimeStateRunning || started.Ready {
		t.Fatal("expected a running container waiting for readiness", started)
	}

	h.pulled = nil
	h.remote = refreshedImageID

	_, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionUpdateRuntime, OperationID: "early"})
	if err == nil || len(h.pulled) != 0 || h.stops != 0 {
		t.Fatal("runtime update admitted while starting", err, h.pulled, h.stops)
	}

	runtimeAction(t, m, d, "stop", "stop")

	if s := runtimeAction(t, m, d, "update_runtime", "retry"); s.State != model.RuntimeStateStopped || s.RuntimeUpdateResult != model.RuntimeUpdateUpdated {
		t.Fatal("could not update after stopping the starting game", s)
	}
}

func TestRuntimeUpdateSharedTagAndPowerState(t *testing.T) {
	root := t.TempDir()
	h := newRuntimeImageHost()
	m := runtimeImageManager(t, root, h)
	a := readyRuntimeFixture()
	a.Ember.Installer = nil
	b := a
	b.ServerID = "second"

	runtimeAction(t, m, a, "install", "install-a")
	runtimeAction(t, m, b, "install", "install-b")
	runtimeAction(t, m, a, "start", "start-a")

	world := filepath.Join(m.root(a.ServerID), "data", "world")
	if err := os.WriteFile(world, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}

	h.remote = refreshedImageID
	a.Ember.Installer = &model.Installer{Type: "steamcmd", AppID: 90}
	h.docker.failInstaller = true

	s := runtimeAction(t, m, a, "update_runtime", "refresh-a")
	if s.State != model.RuntimeStateRunning || s.RuntimeUpdateResult != model.RuntimeUpdateUpdated || h.stops != 1 || !slices.Equal(h.created, []string{fixtureImageID, refreshedImageID}) || !slices.Equal(h.pulled, []string{a.Configuration.Image, b.Configuration.Image, a.Configuration.Image}) {
		t.Fatal(s, h.created, h.pulled, h.stops)
	}

	// The worker clears Busy before releasing its maintenance read lock.
	// Wait for that release before reading the world and calling Prune.
	m.maintenance.Lock()
	data, err := os.ReadFile(world)
	m.maintenance.Unlock()

	if err != nil || string(data) != "saved" {
		t.Fatal("lost world", string(data), err)
	}

	if _, err := m.Prune(t.Context()); err != nil || len(h.removed) != 0 {
		t.Fatal("pruned a selected image with no game container", h.removed, err)
	}

	m.Close()
	m = runtimeImageManager(t, root, h)
	runtimeAction(t, m, b, "start", "start-b")
	runtimeAction(t, m, b, "restart", "restart-b")

	if !slices.Equal(h.created[2:], []string{fixtureImageID, fixtureImageID}) || len(h.pulled) != 3 {
		t.Fatal("other server silently followed tag", h.created, h.pulled)
	}

	runtimeAction(t, m, b, "stop", "stop-b")

	stops := h.stops

	s = runtimeAction(t, m, b, "update_runtime", "refresh-b")
	if s.State != model.RuntimeStateStopped || len(h.created) != 4 || h.stops != stops || s.RuntimeUpdateResult != model.RuntimeUpdateUpdated {
		t.Fatal("stopped server was disturbed", s)
	}

	m.Close()
	m = runtimeImageManager(t, root, h)
	runtimeAction(t, m, b, "start", "start-new-b")

	if h.containers[container(b.ServerID)] != refreshedImageID {
		t.Fatal("stopped selection was not durable")
	}
}

func TestRuntimeUpdatePreflightAndRollback(t *testing.T) {
	for _, tc := range []string{"same", "digest", "pull", "inspect", "launch", "rollback", "disk", "config"} {
		t.Run(tc, func(t *testing.T) {
			h := newRuntimeImageHost()
			m := runtimeImageManager(t, t.TempDir(), h)

			d := readyRuntimeFixture()
			if tc == "digest" {
				d.Configuration.Image = "alpine@" + fixtureImageID
			}

			if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionUpdateRuntime, OperationID: "early"}); err == nil {
				t.Fatal("updated before installation")
			}

			runtimeAction(t, m, d, "install", "install")
			runtimeAction(t, m, d, "start", "start")

			h.docker.failInstaller = true
			h.pulled = nil
			h.remote = refreshedImageID
			wantState, wantResult, wantOp := model.RuntimeStateRunning, model.RuntimeUpdateResult(""), model.OperationFailed

			switch tc {
			case "same", "digest":
				d.Configuration.MemoryMB *= 2
				h.remote, wantResult, wantOp = fixtureImageID, "unchanged", model.OperationSucceeded
			case "pull":
				h.pullErr = errors.New("registry unavailable")
			case "inspect":
				h.lookupErr = errors.New("daemon unavailable")
			case "config":
				d.Ember.Configs = []model.ConfigFile{{Parser: model.ConfigParserJSON, Path: "game.json"}}
				if err := os.WriteFile(filepath.Join(m.root(d.ServerID), "data", "game.json"), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "disk":
				d.Configuration.DiskMB = 1
				if err := os.WriteFile(filepath.Join(m.root(d.ServerID), "data", "large"), make([]byte, 2<<20), 0600); err != nil {
					t.Fatal(err)
				}
			case "launch":
				h.failImage, wantResult = refreshedImageID, "rolled_back"
			case "rollback":
				m.Ownership = func(string, string) error { return errors.New("ownership failure") }
				wantResult, wantState = "rollback_failed", model.RuntimeStateStopped
			}

			s := awaitOperation(t, m, d, "update_runtime", "refresh")
			if s.OperationState != wantOp || s.State != wantState || s.RuntimeUpdateResult != wantResult || s.UpdateIncomplete || !s.CanUpdateRuntime || !slices.Equal(h.pulled, []string{d.Configuration.Image}) {
				t.Fatalf("unexpected update: %+v, pulls: %v", s, h.pulled)
			}

			if wantResult == "unchanged" && !s.RestartRequired {
				t.Fatal("unchanged pull applied pending settings")
			}

			if tc == "launch" {
				if !slices.Equal(h.created, []string{fixtureImageID, refreshedImageID, fixtureImageID}) {
					t.Fatal("rollback did not select old image", h.created)
				}
			} else if tc != "rollback" && (h.stops != 0 || len(h.created) != 1) {
				t.Fatal("preflight interrupted game", h.stops, h.created)
			}
		})
	}
}

func TestRuntimeImageMigrationBeforePeerPull(t *testing.T) {
	for _, haveContainer := range []bool{true, false} {
		h := newRuntimeImageHost()
		m := runtimeImageManager(t, t.TempDir(), h)

		d := readyRuntimeFixture()
		if err := m.persist(d.ServerID, &entry{Installed: true}); err != nil {
			t.Fatal(err)
		}

		if err := os.MkdirAll(filepath.Join(m.root(d.ServerID), "data"), 0700); err != nil {
			t.Fatal(err)
		}

		if haveContainer {
			h.containers[container(d.ServerID)] = fixtureImageID
			h.local = refreshedImageID
		}

		if err := m.RestoreRuntimeImage(d); err != nil {
			t.Fatal(err)
		}

		h.local = refreshedImageID

		runtimeAction(t, m, d, "start", "start")
		d.Configuration.Image = "alpine:other"
		runtimeAction(t, m, d, "restart", "restart")

		if !slices.Equal(h.created, []string{fixtureImageID, refreshedImageID}) || len(h.pulled) != 0 {
			t.Fatal("legacy image or changed Ember reference ignored", h.created, h.pulled)
		}
	}
}

func TestRuntimeImageMigrationPreservesPendingReference(t *testing.T) {
	for _, desired := range []string{"java:21", "java@" + refreshedImageID} {
		h := newRuntimeImageHost()
		m := runtimeImageManager(t, t.TempDir(), h)
		d := readyRuntimeFixture()
		d.Configuration.Image = desired
		h.legacyRef = "java:17"
		h.local = refreshedImageID
		name := container(d.ServerID)
		h.containers[name] = fixtureImageID
		h.docker.states[name] = "running"
		active := d

		active.Configuration.Image = h.legacyRef
		if err := m.persist(d.ServerID, &entry{Installed: true, Revision: model.ContainerRevision(active)}); err != nil {
			t.Fatal(err)
		}

		if err := os.MkdirAll(filepath.Join(m.root(d.ServerID), "data"), 0700); err != nil {
			t.Fatal(err)
		}

		if err := m.RestoreRuntimeImage(d); err != nil {
			t.Fatal(err)
		}

		if s := runtimeAction(t, m, d, "restart", "apply"); s.RestartRequired || h.containers[name] != refreshedImageID || len(h.pulled) > 0 {
			t.Fatal("pending image did not take effect on restart", desired, s, h.created)
		}
	}
}

func TestRuntimeImageMigrationFailureIsolatedUntilRetry(t *testing.T) {
	h := newRuntimeImageHost()
	m := runtimeImageManager(t, t.TempDir(), h)

	d := runtimeFixture()
	if err := m.persist(d.ServerID, &entry{Installed: true}); err != nil {
		t.Fatal(err)
	}

	h.inspectionFailures = 2

	if err := m.RestoreRuntimeImage(d); err == nil {
		t.Fatal("ignored failed migration")
	}

	s, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
	if err != nil || s.Error == "" || !s.Busy || s.CanUpdateRuntime {
		t.Fatal("migration error not surfaced", s, err)
	}

	if _, err := m.Prune(t.Context()); !errors.Is(err, errImageMigration) {
		t.Fatal("cleanup not fenced", err)
	}

	if err := m.pullImage(t.Context(), &entry{}, "docker.io/library/"+d.Configuration.Image); !errors.Is(err, errImageMigration) || len(h.pulled) != 0 {
		t.Fatal("shared tag moved", err, h.pulled)
	}

	other := d
	other.ServerID = "unrelated"
	other.Configuration.Image = "vendor/alpine:3.22"
	other.Ember.Installer = nil
	runtimeAction(t, m, other, "install", "install")

	s, err = m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
	if err != nil || s.Busy || !s.CanUpdateRuntime {
		t.Fatal("failed to retry migration", s, err)
	}

	h.remote = refreshedImageID

	if err := m.pullImage(t.Context(), &entry{}, d.Configuration.Image); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(m.root(d.ServerID), "data"), 0700); err != nil {
		t.Fatal(err)
	}

	runtimeAction(t, m, d, "start", "start")

	if h.created[0] != fixtureImageID {
		t.Fatal("peer changed the recovered selection", h.created)
	}
}

func TestRuntimeImageLocksNormalizeAliasesNotRepositories(t *testing.T) {
	m := &Manager{}

	release, err := m.lockImage(t.Context(), "alpine")
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	for _, alias := range []string{"alpine:latest", "library/alpine", "docker.io/alpine", "index.docker.io/library/alpine:latest"} {
		if unlock, err := m.lockImage(ctx, alias); !errors.Is(err, context.Canceled) {
			if unlock != nil {
				unlock()
			}

			t.Fatal("alias bypassed lock", alias, err)
		}
	}

	for _, ref := range []string{"vendor/alpine", "registry.example.com/alpine", "localhost:5000/library/alpine", "alpine:Latest"} {
		unlock, err := m.lockImage(ctx, ref)
		if err != nil {
			t.Fatal("independent image blocked", ref, err)
		}

		unlock()
	}
}

func TestInterruptedRuntimeReplacement(t *testing.T) {
	for _, active := range []string{"", refreshedImageID} {
		h := newRuntimeImageHost()
		root := t.TempDir()
		m := runtimeImageManager(t, root, h)
		d := runtimeFixture()
		runtimeAction(t, m, d, "install", "install")

		e := &entry{Installed: true, RuntimeImageID: fixtureImageID, RuntimeImageRef: d.Configuration.Image,
			PendingRuntimeUpdate: &runtimeUpdate{Phase: runtimeReplacing, ImageID: refreshedImageID, Ref: d.Configuration.Image, Revision: model.ContainerRevision(d)},
			Status:               model.RuntimeStatus{ServerID: d.ServerID, Operation: model.ServerActionUpdateRuntime, OperationID: "interrupted", Busy: true}}
		if err := m.persist(d.ServerID, e); err != nil {
			t.Fatal(err)
		}

		m.Close()
		m = runtimeImageManager(t, root, h)

		want := model.RuntimeUpdateRolledBack
		if active != "" {
			want = model.RuntimeUpdateUpdated
			h.inspectionFailures = 1
			h.containers[container(d.ServerID)] = active
			h.docker.states[container(d.ServerID)] = "running"
		}

		if err := m.RestoreRuntimeImage(d); err != nil {
			t.Fatal(err)
		}

		s := awaitOperation(t, m, d, "status", "")
		if s.State != model.RuntimeStateRunning || s.RuntimeUpdateResult != want || h.stops != 0 || len(h.pulled) != 1 {
			t.Fatal("interrupted update was not reconciled", s, h.pulled)
		}
	}
}
