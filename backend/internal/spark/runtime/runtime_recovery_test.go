package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/shared/agentidentity"
	"campfire/internal/shared/model"
)

// Place failures at Docker boundaries, after admission has already been saved.
type runtimeFaultHost struct {
	*runtimeImageHost
	afterStart, afterPull, afterPolicy   func()
	rejectStop                           bool
	lastStop                             ContainerStop
	failFinalObservation, failNextStatus bool
}

func (h *runtimeFaultHost) StopContainer(ctx context.Context, stop ContainerStop) error {
	h.lastStop = stop
	if h.rejectStop {
		return errors.New("Docker rejected stop")
	}

	return h.runtimeImageHost.StopContainer(ctx, stop)
}

func (h *runtimeFaultHost) ContainerImageID(ctx context.Context, name string) (string, error) {
	id, err := h.runtimeImageHost.ContainerImageID(ctx, name)
	if h.failFinalObservation && id == refreshedImageID {
		h.failFinalObservation, h.failNextStatus = false, true
	}

	return id, err
}

func (h *runtimeFaultHost) ContainerStatus(ctx context.Context, name string) (string, error) {
	if h.failNextStatus {
		h.failNextStatus = false
		return "", errors.New("Docker observation unavailable")
	}

	return h.runtimeImageHost.ContainerStatus(ctx, name)
}

func (h *runtimeFaultHost) StartContainer(ctx context.Context, name string) error {
	err := h.runtimeImageHost.StartContainer(ctx, name)
	if err == nil && h.afterStart != nil {
		h.afterStart()
	}

	return err
}

func (h *runtimeFaultHost) PullImage(ctx context.Context, ref string, progress io.Writer) error {
	err := h.runtimeImageHost.PullImage(ctx, ref, progress)
	if err == nil && h.afterPull != nil {
		h.afterPull()
	}

	return err
}

func (h *runtimeFaultHost) RestartPolicy(ctx context.Context, name string) (string, string, error) {
	id, policy, err := h.runtimeImageHost.RestartPolicy(ctx, name)
	if h.afterPolicy != nil {
		h.afterPolicy()
	}

	return id, policy, err
}

func TestRuntimeUpdateTransientVerification(t *testing.T) {
	h := &runtimeFaultHost{runtimeImageHost: newRuntimeImageHost()}

	m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: h})
	defer m.Close()

	d := readyRuntimeFixture()
	runtimeAction(t, m, d, "install", "install")
	runtimeAction(t, m, d, "start", "start")

	h.remote = refreshedImageID
	h.afterStart = func() { h.inspectionFailures = 1 }

	s := runtimeAction(t, m, d, "update_runtime", "refresh")
	if s.RuntimeUpdateResult != model.RuntimeUpdateUpdated || s.State != model.RuntimeStateRunning || h.stops != 1 || len(h.created) != 2 || h.containers[container(d.ServerID)] != refreshedImageID {
		t.Fatal("healthy replacement was disturbed", s, h.stops, h.created)
	}
}

func TestRuntimeUpdateExitDuringPreflight(t *testing.T) {
	h := &runtimeFaultHost{runtimeImageHost: newRuntimeImageHost()}
	root := t.TempDir()
	m := NewWithHost(t.Context(), root, Host{Containers: h})
	d := readyRuntimeFixture()
	runtimeAction(t, m, d, "install", "install")
	runtimeAction(t, m, d, "start", "start")

	h.remote = refreshedImageID
	h.afterPolicy = func() { h.docker.states[container(d.ServerID)] = "exited" }
	s := awaitOperation(t, m, d, "update_runtime", "refresh")
	m.Close()

	if s.State != model.RuntimeStateStopped || s.OperationState != model.OperationFailed || s.RuntimeRecoveryPending || h.stops != 0 || len(h.created) != 1 {
		t.Fatal("independent exit triggered a replacement", s, h.stops, h.created)
	}

	m = runtimeImageManager(t, root, h.runtimeImageHost)
	if err := m.RestoreRuntimeImage(d); err != nil {
		t.Fatal(err)
	}

	if s := awaitOperation(t, m, d, "status", ""); s.State != model.RuntimeStateStopped {
		t.Fatal("recovery restarted a game that exited on its own", s)
	}

	runtimeAction(t, m, d, "start", "manual")

	if h.containers[container(d.ServerID)] != fixtureImageID {
		t.Fatal("preflight changed the selection")
	}
}

func TestRuntimeUpdateUnconfirmedRecoveryReleasesLocks(t *testing.T) {
	for _, state := range []string{"restarting", "paused", "running"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newRuntimeImageHost()
				d := runtimeFixture()
				root := t.TempDir()

				m := NewWithHost(t.Context(), root, Host{Containers: h})
				defer m.Close()

				name := container(d.ServerID)
				h.containers[name] = refreshedImageID

				h.docker.states[name] = state
				if state == "running" {
					h.inspectionFailures = 100
				}

				e := &entry{Installed: true, RuntimeImageID: fixtureImageID, RuntimeImageRef: d.Configuration.Image,
					PendingRuntimeUpdate: &runtimeUpdate{Phase: runtimeReplacing, ImageID: refreshedImageID, Ref: d.Configuration.Image, Revision: model.ContainerRevision(d)},
					Status:               model.RuntimeStatus{ServerID: d.ServerID, Operation: model.ServerActionUpdateRuntime, OperationID: "before", Busy: true}}
				if err := m.persist(d.ServerID, e); err != nil {
					t.Fatal(err)
				}

				if err := m.RestoreRuntimeImage(d); err != nil {
					t.Fatal(err)
				}

				time.Sleep(90 * time.Second)
				synctest.Wait()

				s, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
				if err != nil || s.Busy || s.FileSystemBusy || !s.RuntimeRecoveryPending || s.CanUpdateRuntime || s.OperationState != model.OperationFailed || h.stops != 0 || len(h.created) != 0 {
					t.Fatal("recovery did not leave a safe intervention state", s, err)
				}

				if err := m.CanUpdate(); err != nil {
					t.Fatal(err)
				}

				if _, err := m.Prune(t.Context()); err != nil {
					t.Fatal(err)
				}

				if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionRestart, OperationID: "unsafe"}); !errors.Is(err, errRuntimeUnconfirmed) {
					t.Fatal("restart superseded recovery", err)
				}

				if _, err := m.Job(t.Context(), d, model.JobRequest{ServerID: d.ServerID, ID: "transfer", Operation: model.JobOperationExport}); !errors.Is(err, errRuntimeUnconfirmed) {
					t.Fatal("transfer superseded recovery", err)
				}

				h.inspectionFailures = 0

				if state == "running" {
					// A Spark restart retries the saved journal, not a fresh pull.
					m.Close()

					retry := NewWithHost(t.Context(), root, Host{Containers: h})
					defer retry.Close()

					if err := retry.RestoreRuntimeImage(d); err != nil {
						t.Fatal(err)
					}

					s = awaitOperation(t, retry, d, "status", "")
					if s.RuntimeUpdateResult != model.RuntimeUpdateUpdated || s.RuntimeRecoveryPending || h.stops != 0 || len(h.pulled) != 0 {
						t.Fatal(s)
					}

					return
				}

				action := "stop"
				if state == "paused" {
					action = "kill"
				}

				s = runtimeAction(t, m, d, action, "manual")
				if s.RuntimeRecoveryPending || s.State != model.RuntimeStateStopped || h.stops != 1 {
					t.Fatal(s, h.stops)
				}

				m.Close()

				retry := NewWithHost(t.Context(), root, Host{Containers: h})
				defer retry.Close()

				if err := retry.RestoreRuntimeImage(d); err != nil {
					t.Fatal(err)
				}

				if s := awaitOperation(t, retry, d, "status", ""); s.State != model.RuntimeStateStopped || len(h.created) != 0 {
					t.Fatal("recovery undid manual stop", s)
				}
			})
		})
	}
}

func TestRuntimeUpdateCancellationSurvivesFailedStop(t *testing.T) {
	for _, action := range []string{"stop", "kill"} {
		t.Run(action, func(t *testing.T) {
			h := &runtimeFaultHost{runtimeImageHost: newRuntimeImageHost(), rejectStop: true}
			root := t.TempDir()

			m := NewWithHost(t.Context(), root, Host{Containers: h})
			defer m.Close()

			d := runtimeFixture()
			runtimeAction(t, m, d, "install", "install")
			name := container(d.ServerID)
			h.containers[name] = refreshedImageID
			h.docker.states[name] = "running"

			e, err := m.load(d.ServerID)
			if err != nil {
				t.Fatal(err)
			}

			e.PendingRuntimeUpdate = &runtimeUpdate{Phase: runtimeReplacing, ImageID: refreshedImageID, Ref: d.Configuration.Image}

			s := awaitOperation(t, m, d, action, "manual")
			if s.OperationState != model.OperationFailed || !s.RuntimeRecoveryPending || s.State != model.RuntimeStateRunning {
				t.Fatal("failed stop released recovery", s)
			}

			if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStart, OperationID: "unsafe"}); !errors.Is(err, errRuntimeUnconfirmed) {
				t.Fatal("start allowed after failed stop", err)
			}

			m.Close()

			h.rejectStop = false

			retry := NewWithHost(t.Context(), root, Host{Containers: h})
			defer retry.Close()

			if err := retry.RestoreRuntimeImage(d); err != nil {
				t.Fatal(err)
			}

			s = awaitOperation(t, retry, d, "status", "")
			if s.Operation != model.ServerAction(action) || s.OperationID != "manual" || s.RuntimeRecoveryPending || s.State != model.RuntimeStateStopped || h.stops != 1 || (h.lastStop.Signal == "SIGKILL") != (action == "kill") {
				t.Fatal("recovery did not retry the requested stop", s, h.lastStop)
			}

			runtimeAction(t, retry, d, "start", "manual-start")

			if h.containers[name] != fixtureImageID {
				t.Fatal("cancellation promoted the replacement")
			}
		})
	}
}

func TestRuntimeUpdatePreparedExitSurvivesRestart(t *testing.T) {
	h := newRuntimeImageHost()
	root := t.TempDir()
	m := runtimeImageManager(t, root, h)
	d := readyRuntimeFixture()
	runtimeAction(t, m, d, "install", "install")
	runtimeAction(t, m, d, "start", "start")

	e := &entry{Installed: true, RuntimeImageID: fixtureImageID, RuntimeImageRef: d.Configuration.Image,
		PendingRuntimeUpdate: &runtimeUpdate{Phase: runtimePrepared, ImageID: refreshedImageID, Ref: d.Configuration.Image},
		Status:               model.RuntimeStatus{ServerID: d.ServerID, Operation: model.ServerActionUpdateRuntime, OperationID: "prepared", Busy: true}}
	if err := m.persist(d.ServerID, e); err != nil {
		t.Fatal(err)
	}

	m.Close()

	h.docker.states[container(d.ServerID)] = "exited"

	retry := runtimeImageManager(t, root, h)
	if err := retry.RestoreRuntimeImage(d); err != nil {
		t.Fatal(err)
	}

	s := awaitOperation(t, retry, d, "status", "")
	if s.State != model.RuntimeStateStopped || s.RuntimeRecoveryPending || s.RuntimeUpdateResult != "" || s.OperationState != model.OperationFailed || h.stops != 0 || len(h.created) != 1 {
		t.Fatal("prepared update restarted an independent exit", s, h.created)
	}
}

func TestRuntimeUpdateVerifiedBeforeObservationFailure(t *testing.T) {
	h := &runtimeFaultHost{runtimeImageHost: newRuntimeImageHost(), failFinalObservation: true}
	root := t.TempDir()

	m := NewWithHost(t.Context(), root, Host{Containers: h})
	defer m.Close()

	d := readyRuntimeFixture()
	runtimeAction(t, m, d, "install", "install")
	runtimeAction(t, m, d, "start", "start")

	h.remote = refreshedImageID

	s := runtimeAction(t, m, d, "update_runtime", "refresh")
	if h.failFinalObservation || h.failNextStatus || s.RuntimeUpdateResult != model.RuntimeUpdateUpdated || s.Error != "" || s.ErrorCode != "" || s.State != model.RuntimeStateRunning || s.RuntimeRecoveryPending {
		t.Fatal("observation contradicted verified update", s)
	}

	m.Close()

	retry := runtimeImageManager(t, root, h.runtimeImageHost)
	runtimeAction(t, retry, d, "restart", "verify")

	if h.containers[container(d.ServerID)] != refreshedImageID {
		t.Fatal("verified selection lost after restart")
	}
}

func TestRuntimeUpdateUnsyncedReplacement(t *testing.T) {
	root := t.TempDir()
	h := newRuntimeImageHost()
	m := runtimeImageManager(t, root, h)
	d := runtimeFixture()
	runtimeAction(t, m, d, "install", "install")

	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	dir := m.root(d.ServerID)
	if err := os.Chmod(dir, 0300); err != nil {
		t.Fatal(err)
	}

	defer func() {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Error(err)
		}
	}()

	if file, err := os.Open(dir); err == nil {
		_ = file.Close()

		t.Skip("current user can read a write/search-only directory")
	} else if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}

	e.mu.Lock()
	err = m.persistImageState(d.ServerID, e, d.Configuration.Image, refreshedImageID, nil)
	e.mu.Unlock()

	if !errors.Is(err, agentidentity.ErrUnsyncedReplacement) || e.RuntimeImageID != refreshedImageID {
		t.Fatal("visible selection reverted after directory sync failure", e.RuntimeImageID, err)
	}

	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}

	m.Close()

	retry := runtimeImageManager(t, root, h)
	runtimeAction(t, retry, d, "start", "reopen")

	if h.containers[container(d.ServerID)] != refreshedImageID {
		t.Fatal("reopened selection disagrees with visible state")
	}
}

func TestRuntimeUpdateCommitFailure(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "stopped", true: "running"}[running], func(t *testing.T) {
			h := &runtimeFaultHost{runtimeImageHost: newRuntimeImageHost()}
			root := t.TempDir()

			m := NewWithHost(t.Context(), root, Host{Containers: h})
			defer m.Close()

			d := readyRuntimeFixture()
			runtimeAction(t, m, d, "install", "install")
			path := filepath.Join(m.root(d.ServerID), "state.json")
			// Force the final atomic rename to fail, even when running as root.
			blockCommit := func() {
				if err := os.Rename(path, path+".saved"); err != nil {
					t.Error(err)
					return
				}

				if err := os.Mkdir(path, 0700); err != nil {
					t.Error(err)
				}
			}

			if running {
				runtimeAction(t, m, d, "start", "start")

				h.afterStart = blockCommit
			} else {
				h.afterPull = blockCommit
			}

			h.remote = refreshedImageID

			s := awaitOperation(t, m, d, "update_runtime", "refresh")
			if s.OperationState != model.OperationFailed || s.RuntimeUpdateResult != "" || s.RuntimeRecoveryPending != running {
				t.Fatal(s)
			}

			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}

			if err := os.Rename(path+".saved", path); err != nil {
				t.Fatal(err)
			}

			if running {
				if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionRestart, OperationID: "unsafe"}); !errors.Is(err, errRuntimeUnconfirmed) {
					t.Fatal("journal lost in memory", err)
				}
			} else {
				runtimeAction(t, m, d, "start", "after-failure")

				if h.containers[container(d.ServerID)] != fixtureImageID {
					t.Fatal("failed update selected new image in memory")
				}
			}

			m.Close()

			m = runtimeImageManager(t, root, h.runtimeImageHost)
			if err := m.RestoreRuntimeImage(d); err != nil {
				t.Fatal(err)
			}

			s = awaitOperation(t, m, d, "status", "")
			if running && (s.RuntimeUpdateResult != model.RuntimeUpdateUpdated || h.stops != 1) {
				t.Fatal("lost recovery journal", s, h.stops)
			}

			runtimeAction(t, m, d, "restart", "verify-pin")

			want := fixtureImageID
			if running {
				want = refreshedImageID
			}

			if got := h.containers[container(d.ServerID)]; got != want {
				t.Fatal("wrong durable selection", got, want)
			}
		})
	}
}
