package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path"
	"syscall"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

// ContainerSample is an unrounded Docker counters snapshot, injectable in tests.
type ContainerSample struct {
	ID          string      `json:"id"`
	CPU         cpuCounters `json:"cpu_stats"`
	PreviousCPU cpuCounters `json:"precpu_stats"`
	Memory      struct {
		Usage *uint64           `json:"usage"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

type cpuCounters struct {
	Usage struct {
		Total  uint64   `json:"total_usage"`
		PerCPU []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
	System uint64 `json:"system_cpu_usage"`
	Online uint64 `json:"online_cpus"`
}

// Stats reads one raw Linux Docker sample through the same Unix socket as console input.
func (Docker) Stats(ctx context.Context, name string) (ContainerSample, error) {
	client, err := dockerHTTPClient(3 * time.Second)
	if err != nil {
		return ContainerSample{}, err
	}

	return readContainerSample(ctx, client, name)
}

func dockerHTTPClient(timeout time.Duration) (*http.Client, error) {
	socket, err := dockerSocket()
	if err != nil {
		return nil, err
	}

	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}, DisableKeepAlives: true}

	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}, nil
}

func readContainerSample(ctx context.Context, client *http.Client, name string) (ContainerSample, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+name+"/stats?stream=false&one-shot=true", nil)
	if err != nil {
		return ContainerSample{}, err
	}

	response, err := client.Do(request)
	if err != nil {
		return ContainerSample{}, errors.New("Docker usage sample unavailable")
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return ContainerSample{}, errors.New("Docker usage sample unavailable")
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return ContainerSample{}, errors.New("invalid Docker usage sample")
	}

	var sample ContainerSample
	if err := json.Unmarshal(data, &sample); err != nil || sample.ID == "" {
		return ContainerSample{}, errors.New("invalid Docker usage sample")
	}

	return sample, nil
}

// A lifecycle change can replace or stop the sampled container inside the
// one-second cache window. The disk scan has its own, independent lifetime.
type metricsSource struct {
	revision, operationID string
	phase                 model.RuntimeState
	busy                  bool
}

func (e *entry) metricsSource() metricsSource {
	return metricsSource{e.Revision, e.Status.OperationID, e.Status.State, e.Status.Busy}
}

type metricsEntry struct {
	gate             chan struct{}
	source           metricsSource
	running          *model.RunningResources
	usage            model.ResourceUsage
	containerAt      time.Time
	diskAt           time.Time
	previous         ContainerSample
	previousAt       time.Time
	containerSampled time.Time
	diskSampled      time.Time
}

func (m *Manager) metricEntry(id string) *metricsEntry {
	m.metricsMu.Lock()
	defer m.metricsMu.Unlock()

	if m.metrics == nil {
		m.metrics = make(map[string]*metricsEntry)
	}

	if m.metrics[id] == nil {
		m.metrics[id] = &metricsEntry{gate: make(chan struct{}, 1), usage: model.ResourceUsage{ServerID: id, State: model.RuntimeStateUnknown}}
	}

	return m.metrics[id]
}

// Measure samples usage independently of lifecycle locks and coalesces concurrent readers.
func (m *Manager) Measure(ctx context.Context, d model.Deployment) (model.ResourceUsage, error) {
	return m.measure(ctx, &d, nil)
}

func (m *Manager) measure(ctx context.Context, d *model.Deployment, status *model.RuntimeStatus) (model.ResourceUsage, error) {
	if !utils.IsValidResourceID(d.ServerID) {
		return model.ResourceUsage{}, errors.New("invalid server identity")
	}

	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	entry := m.metricEntry(d.ServerID)
	select {
	case entry.gate <- struct{}{}:
		defer func() { <-entry.gate }()
	case <-ctx.Done():
		return model.ResourceUsage{}, ctx.Err()
	}

	state, err := m.load(d.ServerID)
	if err != nil {
		return model.ResourceUsage{}, err
	}

	if !state.mu.TryLock() {
		usage := entry.snapshot()
		usage.ContainerError = "Runtime status is busy; usage may be stale."
		usage.DiskQuotaEnforced = false
		usage.DiskQuotaError = "Runtime status is busy; quota verification is unavailable."

		return usage, nil
	}

	source := state.metricsSource()
	installed, operation := state.Installed, state.Status.Operation
	active, accounted, verified := state.RunningResources, state.AccountedDiskMB, state.LastVerifiedQuotaMB
	state.mu.Unlock()

	now := time.Now()
	if now.Sub(entry.containerAt) >= time.Second || entry.source != source {
		entry.containerAt, entry.source, entry.running = now, source, nil
		entry.usage.CPUPercent, entry.usage.MemoryBytes = nil, nil
		entry.usage.ContainerError = ""
		entry.usage.SampledAt = 0
		entry.usage.StartedAt, entry.usage.StoppedAt = 0, 0

		name := container(d.ServerID)
		if source.busy && operation == model.ServerActionInstall {
			name += "-install"
		}

		process, inspectErr := observeProcess(ctx, m.containers(), name)

		actual := process.Status
		if inspectErr == nil {
			if process.StartedAt.Unix() > 0 {
				entry.usage.StartedAt = process.StartedAt.Unix()
			}

			if process.FinishedAt.Unix() > 0 {
				entry.usage.StoppedAt = process.FinishedAt.Unix()
			}
		} else {
			actual = "unknown"
		}

		entry.usage.State = model.RuntimeState(actual)
		if inspectErr != nil {
			entry.usage.State = model.RuntimeStateUnknown
			entry.usage.ContainerError = "Docker state unavailable."
		} else if actual == "running" || actual == "paused" {
			if !source.busy || source.phase == model.RuntimeStateRunning || source.phase == model.RuntimeStatePaused {
				entry.running = activeContainerResources(active, source.revision, d)
			}

			provider, ok := m.hostProvider().(interface {
				Stats(context.Context, string) (ContainerSample, error)
			})
			if !ok {
				entry.usage.ContainerError = "Docker usage sampling unavailable."
			} else {
				sample, sampleErr := provider.Stats(ctx, name)
				if sampleErr != nil {
					entry.usage.ContainerError = "Docker usage sample unavailable."
				} else {
					previous := sample.PreviousCPU
					if previous.System == 0 && entry.previous.ID == sample.ID && now.Sub(entry.previousAt) <= 10*time.Minute {
						previous = entry.previous.CPU
					}

					entry.usage.CPUPercent = cpuPercent(sample.CPU, previous)
					entry.usage.MemoryBytes = memoryBytes(sample)
					entry.usage.SampledAt = now.Unix()
					entry.containerSampled = now
					entry.previous, entry.previousAt = sample, now
				}
			}
		} else if inactiveOrMissing(actual) {
			zeroCPU, zeroMemory := float64(0), int64(0)
			entry.usage.CPUPercent, entry.usage.MemoryBytes = &zeroCPU, &zeroMemory
			entry.usage.SampledAt = now.Unix()
			entry.containerSampled = now
			entry.previous = ContainerSample{}
		} else {
			entry.usage.State = model.RuntimeStateUnknown
			entry.usage.ContainerError = "Docker state unavailable."
		}

		if inactiveContainer(actual) {
			entry.usage.State = model.RuntimeStateStopped
		}

		if actual == "missing" {
			entry.usage.State = model.RuntimeStateNotInstalled
			if installed {
				entry.usage.State = model.RuntimeStateStopped
			}

			if source.phase == model.RuntimeStateDeleted {
				entry.usage.State = model.RuntimeStateDeleted
			}
		}

		if source.busy {
			entry.usage.State = source.phase
		}
	}

	if now.Sub(entry.diskAt) >= 30*time.Second {
		entry.diskAt = now
		diskCtx, stop := context.WithTimeout(ctx, 2*time.Second)
		bytes, accounting, diskErr := m.measureDisk(diskCtx, d.ServerID)

		stop()

		entry.usage.DiskError = ""
		if diskErr != nil {
			entry.usage.DiskError = "Game-data size unavailable; last successful reading may be stale."
		} else {
			entry.usage.DiskBytes = &bytes
			entry.usage.DiskAccounting = accounting
			entry.diskSampled = time.Now()
			entry.usage.DiskSampledAt = entry.diskSampled.Unix()
		}
	}

	entry.usage.DiskQuotaEnforced = false
	entry.usage.DiskQuotaError = ""

	disk := accounted
	if m.Quota != nil {
		disk = m.verifyMetricsQuota(ctx, d, entry, verified)
	}

	if status != nil {
		// A restart may have crossed the Docker reads. Without a matching
		// source, returning counters alone would invite a reserved-limit fallback.
		if !state.mu.TryLock() {
			return model.ResourceUsage{ServerID: d.ServerID, State: source.phase}, nil
		}

		current := state.metricsSource()
		status.Busy, status.FileSystemBusy = current.busy, state.Status.FileSystemBusy
		state.mu.Unlock()

		if source != current {
			return model.ResourceUsage{ServerID: d.ServerID, State: current.phase}, nil
		}

		if running := entry.running; running != nil {
			status.RunningResources = &model.RunningResources{CPULimit: running.CPULimit, MemoryMB: running.MemoryMB, DiskMB: disk}
		}
	}

	return entry.snapshot(), nil
}

func (m *Manager) verifyMetricsQuota(ctx context.Context, d *model.Deployment, entry *metricsEntry, verified *int64) *int64 {
	// A saved edit need not have reached the mounted volume. Check the last
	// observed limit, including an explicit zero, rather than trusting it.
	running := entry.usage.State == model.RuntimeStateRunning || entry.usage.State == model.RuntimeStatePaused

	limit := &d.Configuration.DiskMB
	if running && verified != nil {
		limit = verified
	}

	if *limit == 0 && !running {
		return nil
	}

	volume, err := m.volume(d.ServerID)
	if err != nil || m.Quota.Verify(ctx, volume, *limit) != nil {
		entry.usage.DiskQuotaError = "The configured game-data quota could not be verified. Check host filesystem quotas and apply the allocation by starting the server."
		return nil
	}

	entry.usage.DiskQuotaEnforced = *limit > 0

	return limit
}

func (entry *metricsEntry) snapshot() model.ResourceUsage {
	usage := entry.usage
	if !entry.containerSampled.IsZero() {
		usage.SampleAgeSeconds = int64(time.Since(entry.containerSampled).Seconds())
	}

	if !entry.diskSampled.IsZero() {
		usage.DiskAgeSeconds = int64(time.Since(entry.diskSampled).Seconds())
	}

	return usage
}

func cpuPercent(current, previous cpuCounters) *float64 {
	cpus := current.Online
	if cpus == 0 {
		cpus = uint64(len(current.Usage.PerCPU))
	}

	if previous.System == 0 || cpus == 0 || current.System <= previous.System || current.Usage.Total < previous.Usage.Total {
		return nil
	}

	value := float64(current.Usage.Total-previous.Usage.Total) / float64(current.System-previous.System) * float64(cpus) * 100
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}

	return &value
}

func memoryBytes(sample ContainerSample) *int64 {
	if sample.Memory.Usage == nil || *sample.Memory.Usage > math.MaxInt64 {
		return nil
	}

	usage := *sample.Memory.Usage

	cache, ok := sample.Memory.Stats["total_inactive_file"]
	if !ok {
		cache = sample.Memory.Stats["inactive_file"]
	}

	if cache <= usage {
		usage -= cache
	}

	value := int64(usage)

	return &value
}

// Stat_t.Dev is uint64 on Linux and int32 on Darwin.
type deviceID uint64

type inodeKey struct {
	device deviceID
	inode  uint64
}

func measureData(ctx context.Context, directory string) (int64, error) {
	parent, err := os.OpenRoot(directory)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, err
	}

	defer func() { _ = parent.Close() }()

	info, err := parent.Lstat("data")
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}

	if err != nil || !info.IsDir() {
		return 0, errors.New("game data is not a directory")
	}

	root, err := parent.OpenRoot("data")
	if err != nil {
		return 0, err
	}

	defer func() { _ = root.Close() }()

	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return 0, errors.New("game data changed during sampling")
	}

	var total int64

	var count int

	seen := make(map[inodeKey]bool)

	var walk func(string, int) error

	walk = func(name string, depth int) error {
		if depth > 128 {
			return errors.New("game-data sample exceeds depth bound")
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		directory, err := root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}

		defer func() { _ = directory.Close() }()

		for {
			children, readErr := directory.ReadDir(128)
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				return readErr
			}

			for _, child := range children {
				count++
				if count > 100000 {
					return errors.New("game-data sample exceeds entry bound")
				}

				if err := ctx.Err(); err != nil {
					return err
				}

				childName := path.Join(name, child.Name())

				info, err := root.Lstat(childName)
				if err != nil {
					return err
				}

				if !info.IsDir() && !info.Mode().IsRegular() {
					continue
				}

				if stat, ok := info.Sys().(*syscall.Stat_t); ok {
					key := inodeKey{deviceID(stat.Dev), stat.Ino}
					if seen[key] {
						continue
					}

					seen[key] = true
				}

				if info.IsDir() {
					if err := walk(childName, depth+1); err != nil {
						return err
					}
				} else {
					if info.Size() < 0 || info.Size() > math.MaxInt64-total {
						return errors.New("invalid game-data size")
					}

					total += info.Size()
				}
			}

			if errors.Is(readErr, io.EOF) || len(children) == 0 {
				return nil
			}
		}
	}
	err = walk(".", 0)

	return total, err
}
