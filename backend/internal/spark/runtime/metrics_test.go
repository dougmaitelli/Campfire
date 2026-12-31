package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"campfire/internal/shared/model"
)

func sample(t *testing.T, id string, total, system uint64) ContainerSample {
	t.Helper()

	var result ContainerSample
	if err := json.Unmarshal([]byte(`{"id":"`+id+`","memory_stats":{"usage":1048576,"stats":{"inactive_file":262144}}}`), &result); err != nil {
		t.Fatal(err)
	}

	result.CPU.System = system
	result.CPU.Online = 4
	result.CPU.Usage.Total = total

	return result
}

type metricsDocker struct {
	*fakeDocker
	statsMu sync.Mutex
	samples []ContainerSample
	calls   int
	fail    bool
	started time.Time
	stopped time.Time
}

func (d *metricsDocker) Run(ctx context.Context, input io.Reader, args ...string) (string, error) {
	out, err := d.fakeDocker.Run(ctx, input, args...)
	if err != nil || len(args) < 3 || args[2] != inspectProcessFormat {
		return out, err
	}

	var state ProcessState
	if err := json.Unmarshal([]byte(out), &state); err != nil {
		return "", err
	}

	state.StartedAt, state.FinishedAt = d.started, d.stopped
	data, err := json.Marshal(state)

	return string(data), err
}

func metricsStatus(t *testing.T, m *Manager, d model.Deployment) model.RuntimeStatus {
	t.Helper()

	status, err := m.Execute(t.Context(), d, model.RuntimeRequest{ServerID: d.ServerID, Action: model.ServerActionMetrics})
	if err != nil || status.Metrics == nil {
		t.Fatalf("metrics request failed: %+v, %v", status, err)
	}

	return status
}

func TestMetricsPausedDiskLimit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		quota  bool
		active int64
		staged int64
	}{
		{"verified unlimited", true, 0, 32},
		{"verified limited", true, 16, 0},
		{"accounted unlimited", false, 0, 32},
		{"accounted limited", false, 16, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := readyRuntimeFixture()
			d.Configuration.DiskMB = tc.active
			m := newTestManager(t.Context(), t.TempDir())
			t.Cleanup(m.Close)

			docker := &fakeDocker{states: make(map[string]string)}
			m.Docker, m.Ownership = docker, func(string, string) error { return nil }
			m.Quota = nil

			q := &pendingQuota{}
			if tc.quota {
				m.Quota = q
			}

			awaitOperation(t, m, d, "install", "install")
			awaitOperation(t, m, d, "start", "start")
			docker.mu.Lock()
			docker.states[container(d.ServerID)] = "paused"
			docker.mu.Unlock()

			d.Configuration.DiskMB = tc.staged

			s := metricsStatus(t, m, d)
			if s.State != model.RuntimeStatePaused || s.RunningResources == nil || s.RunningResources.DiskMB == nil || *s.RunningResources.DiskMB != tc.active {
				t.Fatalf("paused container lost active disk limit: %+v", s.RunningResources)
			}

			if s.Metrics.DiskQuotaError != "" || s.Metrics.DiskQuotaEnforced != (tc.quota && tc.active > 0) {
				t.Fatalf("quota check did not follow the mounted volume: %+v", s.Metrics)
			}

			if tc.quota {
				q.limit = 8

				s = metricsStatus(t, m, d)
				if s.RunningResources == nil || s.RunningResources.DiskMB != nil || s.Metrics.DiskQuotaEnforced || s.Metrics.DiskQuotaError == "" {
					t.Fatalf("reported an unverified quota: %+v, %+v", s.RunningResources, s.Metrics)
				}
			}
		})
	}
}

type restartingMetricsDocker struct {
	*metricsDocker
	state *entry
}

func (d *restartingMetricsDocker) Stats(ctx context.Context, name string) (ContainerSample, error) {
	sample, err := d.metricsDocker.Stats(ctx, name)
	d.state.mu.Lock()
	d.state.Status = model.RuntimeStatus{State: model.RuntimeStateRestarting, Busy: true, OperationID: "restart"}
	d.state.mu.Unlock()

	return sample, err
}

func TestMetricsDiscardCountersWhenRestartCrossesSample(t *testing.T) {
	m := newTestManager(t.Context(), t.TempDir())
	t.Cleanup(m.Close)

	d := readyRuntimeFixture()

	state, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	state.mu.Lock()
	state.Status.State = model.RuntimeStateRunning
	state.RunningResources = d.Configuration.RunningResources()
	state.mu.Unlock()

	m.Docker = &restartingMetricsDocker{
		metricsDocker: &metricsDocker{
			fakeDocker: &fakeDocker{states: map[string]string{container(d.ServerID): "running"}},
			samples:    []ContainerSample{sample(t, "old", 100, 1000)},
		},
		state: state,
	}

	s := metricsStatus(t, m, d)
	if s.State != model.RuntimeStateRestarting || !s.Busy || s.RunningResources != nil ||
		s.Metrics.MemoryBytes != nil || s.Metrics.SampledAt != 0 {
		t.Fatalf("counter from an unconfirmed container escaped: %+v, %+v", s, s.Metrics)
	}
}

func TestMetricsOnlyUseMatchingLegacyRevision(t *testing.T) {
	m := newTestManager(t.Context(), t.TempDir())
	t.Cleanup(m.Close)

	d := readyRuntimeFixture()
	d.Configuration.CPULimit = 2
	m.Docker = &fakeDocker{states: map[string]string{container(d.ServerID): "running"}}

	state, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	state.mu.Lock()
	state.Revision = model.ContainerRevision(d)
	state.mu.Unlock()

	if s := metricsStatus(t, m, d); s.RunningResources == nil || s.RunningResources.CPULimit != 2 {
		t.Fatalf("matching revision not recognized: %+v", s.RunningResources)
	}

	d.Configuration.CPULimit = 4
	m.metricEntry(d.ServerID).containerAt = time.Time{}

	if s := metricsStatus(t, m, d); s.RunningResources != nil {
		t.Fatalf("staged deployment supplied unconfirmed limits: %+v", s.RunningResources)
	}
}

func TestMetricsPreserveDockerLifecycleTimes(t *testing.T) {
	for _, state := range []string{"running", "exited"} {
		t.Run(state, func(t *testing.T) {
			m := newTestManager(t.Context(), t.TempDir())
			defer m.Close()

			d := runtimeFixture()
			started := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
			stopped := time.Time{}

			if state == "exited" {
				stopped = time.Now().Add(-time.Hour).Truncate(time.Second)
			}

			m.Docker = &metricsDocker{fakeDocker: &fakeDocker{states: map[string]string{container(d.ServerID): state}}, samples: []ContainerSample{sample(t, "a", 100, 1000)}, started: started, stopped: stopped}
			usage, err := m.Measure(t.Context(), d)

			if err != nil || usage.StartedAt != started.Unix() {
				t.Fatal("lost Docker start time", usage, err)
			}

			if state == "running" && usage.StoppedAt != 0 || state == "exited" && usage.StoppedAt != stopped.Unix() {
				t.Fatal("incorrect Docker stop time", usage)
			}
		})
	}
}

func (d *metricsDocker) Stats(context.Context, string) (ContainerSample, error) {
	d.statsMu.Lock()
	defer d.statsMu.Unlock()

	d.calls++
	if d.fail {
		return ContainerSample{}, errors.New("private-docker-error")
	}

	return d.samples[min(d.calls-1, len(d.samples)-1)], nil
}

func TestMetricsCountersAndMemoryCache(t *testing.T) {
	for _, tc := range []struct {
		name              string
		current, previous cpuCounters
		want              *float64
	}{
		{"idle", sample(t, "a", 100, 2000).CPU, sample(t, "a", 100, 1000).CPU, new(float64(0))},
		{"multiple cores", sample(t, "a", 900, 2000).CPU, sample(t, "a", 100, 1000).CPU, new(float64(320))},
		{"first sample", sample(t, "a", 100, 1000).CPU, cpuCounters{}, nil},
		{"reset", sample(t, "a", 50, 2000).CPU, sample(t, "a", 100, 1000).CPU, nil},
		{"zero system delta", sample(t, "a", 200, 1000).CPU, sample(t, "a", 100, 1000).CPU, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cpuPercent(tc.current, tc.previous)
			if tc.want == nil {
				if got != nil {
					t.Fatal("unknown CPU reported as measured", *got)
				}
			} else if got == nil || math.Abs(*got-*tc.want) > 0.00001 {
				t.Fatal("incorrect core normalization", got, tc.want)
			}
		})
	}

	current := sample(t, "a", 200, 2000)
	current.CPU.Online = 0

	current.CPU.Usage.PerCPU = []uint64{1, 1}
	if got := cpuPercent(current.CPU, sample(t, "a", 100, 1000).CPU); got == nil || *got != 20 {
		t.Fatal("per-CPU fallback incorrect", got)
	}

	for _, cache := range []string{"total_inactive_file", "inactive_file"} {
		current.Memory.Stats = map[string]uint64{cache: 262144}
		if got := memoryBytes(current); got == nil || *got != 786432 {
			t.Fatal("cache not excluded", cache, got)
		}
	}

	current.Memory.Stats = map[string]uint64{"inactive_file": 1 << 30}
	if got := memoryBytes(current); got == nil || *got != 1048576 {
		t.Fatal("cache larger than usage underflowed", got)
	}

	current.Memory.Usage = nil
	if got := memoryBytes(current); got != nil {
		t.Fatal("missing memory treated as zero")
	}
}

func TestMetricsSamplingCachesAndPreservesUnknowns(t *testing.T) {
	ctx := context.Background()
	d := runtimeFixture()

	m := newTestManager(ctx, t.TempDir())
	defer m.Close()

	docker := &metricsDocker{fakeDocker: &fakeDocker{states: map[string]string{container(d.ServerID): "running"}}, samples: []ContainerSample{sample(t, "first", 100, 1000), sample(t, "first", 200, 2000), sample(t, "replacement", 5, 3000)}}
	m.Docker = docker

	data := filepath.Join(m.root(d.ServerID), "data")
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(data, "save"), []byte("actual-game-data"), 0600); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()

			usage, err := m.Measure(ctx, d)
			if err != nil {
				t.Error(err)
				return
			}

			if usage.CPUPercent != nil || usage.MemoryBytes == nil || *usage.MemoryBytes != 786432 || usage.DiskBytes == nil || *usage.DiskBytes != 16 {
				t.Error("incorrect first sample", usage)
			}
		}()
	}

	wg.Wait()

	if docker.calls != 1 {
		t.Fatal("concurrent reads duplicated Docker samples", docker.calls)
	}

	entry := m.metricEntry(d.ServerID)
	entry.containerAt = time.Now().Add(-2 * time.Second)

	usage, err := m.Measure(ctx, d)
	if err != nil || usage.CPUPercent == nil || *usage.CPUPercent != 40 || usage.SampledAt == 0 || usage.DiskSampledAt == 0 {
		t.Fatal("counter delta not measured", usage, err)
	}

	entry.containerAt = time.Now().Add(-2 * time.Second)

	usage, err = m.Measure(ctx, d)
	if err != nil || usage.CPUPercent != nil {
		t.Fatal("replacement container reused old CPU baseline", usage, err)
	}

	docker.fail = true
	entry.containerAt = time.Now().Add(-2 * time.Second)
	usage, err = m.Measure(ctx, d)

	encoded, encodeErr := json.Marshal(usage)
	if err != nil || encodeErr != nil || usage.CPUPercent != nil || usage.MemoryBytes != nil || usage.ContainerError == "" || strings.Contains(string(encoded), "private-docker-error") {
		t.Fatal("failed sample became zero or leaked diagnostics", usage, err)
	}

	docker.mu.Lock()
	docker.states[container(d.ServerID)] = "exited"
	docker.mu.Unlock()

	entry.containerAt = time.Now().Add(-2 * time.Second)

	usage, err = m.Measure(ctx, d)
	if err != nil || usage.CPUPercent == nil || *usage.CPUPercent != 0 || usage.MemoryBytes == nil || *usage.MemoryBytes != 0 || usage.State != "stopped" {
		t.Fatal("confirmed stopped container did not report zero", usage, err)
	}
}

func TestMetricsDiskContainmentAndLastSuccessfulReading(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()

	data := filepath.Join(directory, "data")
	if err := os.MkdirAll(filepath.Join(data, "nested"), 0700); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(data, "nested", "save")
	if err := os.WriteFile(file, []byte("measured"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Link(file, filepath.Join(data, "hardlink")); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "private"), make([]byte, 1024), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(data, "escape")); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(directory, "backups"), 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(directory, "backups", "archive"), make([]byte, 4096), 0600); err != nil {
		t.Fatal(err)
	}

	if got, err := measureData(ctx, directory); err != nil || got != 8 {
		t.Fatal("scan counted links or backups", got, err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()

	if _, err := measureData(cancelled, directory); !errors.Is(err, context.Canceled) {
		t.Fatal("scan ignored cancellation", err)
	}

	m := newTestManager(ctx, t.TempDir())
	defer m.Close()

	d := runtimeFixture()

	m.Docker = &fakeDocker{states: map[string]string{}}
	if err := os.MkdirAll(m.root(d.ServerID), 0700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(m.root(d.ServerID), "data")); err != nil {
		t.Fatal(err)
	}

	entry := m.metricEntry(d.ServerID)
	entry.usage.DiskBytes = new(int64(42))
	entry.usage.DiskSampledAt = time.Now().Add(-time.Minute).Unix()
	entry.diskSampled = time.Now().Add(-time.Minute)

	usage, err := m.Measure(ctx, d)
	if err != nil || usage.DiskError == "" || usage.DiskBytes == nil || *usage.DiskBytes != 42 || usage.DiskAgeSeconds < 60 {
		t.Fatal("failed scan discarded last reading or followed data symlink", usage, err)
	}
}

func TestMetricsDoNotWaitForLifecycleLock(t *testing.T) {
	m := newTestManager(context.Background(), t.TempDir())
	defer m.Close()

	d := runtimeFixture()

	entry, err := m.load(d.ServerID)
	if err != nil {
		t.Fatal(err)
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	usage, err := m.Measure(ctx, d)
	if err != nil || usage.ContainerError == "" || usage.SampledAt != 0 {
		t.Fatal("busy lifecycle was treated as a fresh sample", usage, err)
	}
}

type metricRoundTripper func(*http.Request) (*http.Response, error)

func (f metricRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDockerMetricsHTTPValidation(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		fail       bool
	}{
		{"valid", `{"id":"container","cpu_stats":{"system_cpu_usage":1000},"memory_stats":{"usage":128}}`, 200, false},
		{"missing container", `private-error`, 404, true},
		{"malformed", `{"id":`, 200, true},
		{"missing identity", `{}`, 200, true},
		{"oversized", strings.Repeat(" ", (1<<20)+1), 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: metricRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.Path != "/containers/campfire-game/stats" || r.URL.Query().Get("stream") != "false" || r.URL.Query().Get("one-shot") != "true" {
					t.Error("unexpected Docker stats request", r.URL)
				}

				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
			})}

			got, err := readContainerSample(context.Background(), client, "campfire-game")
			if tc.fail {
				if err == nil || strings.Contains(err.Error(), "private-error") {
					t.Fatal("invalid response accepted or leaked", err)
				}
			} else if err != nil || got.Memory.Usage == nil || *got.Memory.Usage != 128 {
				t.Fatal(got, err)
			}
		})
	}
}
