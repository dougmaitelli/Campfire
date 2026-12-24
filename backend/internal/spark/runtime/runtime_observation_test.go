package runtime

import (
	"context"
	"errors"
	"testing"

	"campfire/internal/shared/model"
)

type prepareFailureQuota struct {
	fakeQuota
	failure error
}

func (q prepareFailureQuota) Prepare(context.Context, string, int64) error { return q.failure }

func TestObservationCompletionReplayAndPoll(t *testing.T) {
	m := newTestManager(t.Context(), t.TempDir())
	t.Cleanup(m.Close)

	d := runtimeFixture()
	m.Docker = &fakeDocker{states: make(map[string]string)}
	failure := quotaError(errors.New("prepare failed"))
	m.Quota = prepareFailureQuota{failure: failure}
	done := make(chan struct{})
	close(done)
	m.logMonitors = map[string]*logMonitor{d.ServerID: {done: done, failure: "log source unavailable"}}

	q := model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionInstall, OperationID: "failed-install"}
	runWithoutPolling(t, m, d, q)

	replay, err := m.Execute(t.Context(), d, q)
	if err != nil {
		t.Fatal(err)
	}

	if replay.OperationState != model.OperationFailed || replay.DiskQuotaError != failure.Error() || replay.DiskQuotaErrorCode != model.RuntimeQuotaUnavailable || replay.LogObservation != nil || !replay.ContainerAbsent || !replay.DiskQuotaEnforced {
		t.Fatalf("completion replay: %+v", replay)
	}

	poll := awaitOperation(t, m, d, "status", "")
	if poll.OperationID != q.OperationID || poll.OperationState != model.OperationFailed || poll.DiskQuotaError != "" || poll.DiskQuotaErrorCode != "" || !poll.DiskQuotaEnforced || poll.LogObservation == nil || poll.LogObservation.Error != "log source unavailable" {
		t.Fatalf("poll: %+v", poll)
	}
}

func TestObservationReplacesOnlySharedFields(t *testing.T) {
	logs := &model.LogObservation{Error: "retained"}
	dst := model.RuntimeStatus{OperationID: "keep", DiskQuotaError: "prior", DiskQuotaErrorCode: model.RuntimeQuotaUnavailable, ContainerAbsent: true}
	dst.LogObservation = logs
	disk := int64(128)
	resources := &model.RunningResources{DiskMB: &disk}
	src := model.RuntimeStatus{State: model.RuntimeStateRunning, Ready: true, ActiveRevision: "rev", VerifiedDiskMB: &disk, RunningResources: resources, RestartRequired: true, DiskQuotaEnforced: true}
	applyObservation(&dst, src)

	if dst.OperationID != "keep" || dst.LogObservation != logs || dst.DiskQuotaError != "prior" || dst.DiskQuotaErrorCode != model.RuntimeQuotaUnavailable {
		t.Fatalf("caller fields overwritten: %+v", dst)
	}

	if dst.ContainerAbsent || dst.State != src.State || !dst.Ready || dst.ActiveRevision != "rev" || dst.VerifiedDiskMB != &disk || dst.RunningResources != resources || !dst.RestartRequired || !dst.DiskQuotaEnforced {
		t.Fatalf("incomplete refresh: %+v", dst)
	}
}

type failedProcessHost struct {
	dockerHost
	err error
}

func (h failedProcessHost) InspectProcess(context.Context, string) (ProcessState, error) {
	return ProcessState{}, h.err
}

func TestObservationFailureOnCompletionAndPoll(t *testing.T) {
	d := runtimeFixture()
	failure := errors.New("inspect unavailable")
	host := failedProcessHost{dockerHost{&fakeDocker{states: make(map[string]string)}}, failure}
	m := NewWithHost(t.Context(), t.TempDir(), Host{Containers: host, Quota: fakeQuota{}})
	t.Cleanup(m.Close)

	done := make(chan struct{})
	close(done)
	m.logMonitors = map[string]*logMonitor{d.ServerID: {done: done}}
	q := model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionInstall, OperationID: "inspect-failure"}
	runWithoutPolling(t, m, d, q)

	if _, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus}); !errors.Is(err, failure) {
		t.Fatalf("poll error: %v", err)
	}

	replay, err := m.Execute(t.Context(), d, q)
	if err != nil || replay.State != model.RuntimeStateUnknown || replay.Ready || replay.OperationState != model.OperationFailed || replay.ErrorCode != model.RuntimeDockerFailed {
		t.Fatalf("replay after failed poll: %+v, %v", replay, err)
	}
}

// A status poll would overwrite the worker's observations. The worker holds
// the maintenance read lock until it has published its result.
func runWithoutPolling(t *testing.T, m *Manager, d model.Deployment, q model.RuntimeRequest) {
	t.Helper()

	if _, err := m.Execute(t.Context(), d, q); err != nil {
		t.Fatal(err)
	}

	m.maintenance.Lock()
	defer m.maintenance.Unlock()
}
