package runtime

import (
	"context"
	"errors"
	"io"
	"testing"

	"campfire/internal/shared/model"
)

type failingRestartDocker struct {
	*metricsDocker
	failStop bool
}

func (d *failingRestartDocker) Run(ctx context.Context, input io.Reader, args ...string) (string, error) {
	if d.failStop && args[0] == "stop" {
		return "", errors.New("stop failed")
	}

	return d.metricsDocker.Run(ctx, input, args...)
}

func TestPendingContainerSettingsSurviveSparkRestartAndFailedRestart(t *testing.T) {
	d := readyRuntimeFixture()
	d.Configuration.CPULimit, d.Configuration.DiskMB = 2, 16
	original := d.Configuration
	directory := t.TempDir()
	docker := &failingRestartDocker{metricsDocker: &metricsDocker{
		fakeDocker: &fakeDocker{states: make(map[string]string)},
		samples:    []ContainerSample{sample(t, "original", 100, 1000)},
	}}
	quota := &pendingQuota{}
	m := newTestManager(t.Context(), directory)
	m.Docker, m.Quota, m.Ownership = docker, quota, func(string, string) error { return nil }

	awaitOperation(t, m, d, "install", "install")
	awaitOperation(t, m, d, "start", "start")

	// Emulate a container created before Spark recorded its active revision.
	e, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	e.mu.Lock()
	e.Revision = ""
	e.RunningResources = nil
	e.mu.Unlock()

	if err := m.RememberContainerConfiguration(d); err != nil {
		t.Fatal(err)
	}

	d.Configuration.CPULimit, d.Configuration.DiskMB = 4, 32
	d.Configuration.MemoryMB += 64

	status, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
	if err != nil || !status.RestartRequired {
		t.Fatal("container change did not request a restart", status, err)
	}

	m.Close()
	m = newTestManager(t.Context(), directory)
	m.Docker, m.Quota, m.Ownership = docker, quota, func(string, string) error { return nil }
	t.Cleanup(m.Close)

	checkMetrics := func(want model.RuntimeConfiguration, bytes int64) {
		t.Helper()

		s := metricsStatus(t, m, d)

		r := s.RunningResources
		if r == nil || r.CPULimit != want.CPULimit || r.MemoryMB != want.MemoryMB || r.DiskMB == nil || *r.DiskMB != want.DiskMB || len(r.Ports) != 0 {
			t.Fatalf("wrong measured limits: %+v, want %v cores, %d MB memory and %d MB disk", r, want.CPULimit, want.MemoryMB, want.DiskMB)
		}

		if !s.Metrics.DiskQuotaEnforced || s.Metrics.DiskQuotaError != "" || s.Metrics.MemoryBytes == nil || *s.Metrics.MemoryBytes != bytes {
			t.Fatalf("metrics do not match the active container: %+v", s.Metrics)
		}
	}

	checkMetrics(original, 768<<10)

	status, err = m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionStatus})
	if err != nil || !status.RestartRequired || status.RunningResources == nil || status.RunningResources.MemoryMB != original.MemoryMB {
		t.Fatal("Spark restart lost the active container revision", status, err)
	}

	docker.failStop = true

	status = awaitOperation(t, m, d, "restart", "failed-restart")
	if status.OperationState != model.OperationFailed || !status.RestartRequired {
		t.Fatal("failed restart cleared pending settings", status)
	}

	checkMetrics(original, 768<<10)

	docker.failStop = false

	status = awaitOperation(t, m, d, "restart", "successful-restart")
	if status.OperationState != model.OperationSucceeded || status.RestartRequired || status.RunningResources == nil || status.RunningResources.MemoryMB != d.Configuration.MemoryMB {
		t.Fatal("successful restart did not apply saved settings", status)
	}

	// The replacement must not be paired with the previous cached counters.
	replacement := sample(t, "replacement", 5, 3000)
	replacement.Memory.Usage = new(uint64(2 << 20))
	docker.samples = []ContainerSample{replacement}

	checkMetrics(d.Configuration, 1792<<10)

	awaitOperation(t, m, d, "stop", "stop")

	if stopped := metricsStatus(t, m, d); stopped.State != model.RuntimeStateStopped || stopped.RunningResources != nil {
		t.Fatalf("stopped game retained running limits: %+v", stopped)
	}
}
