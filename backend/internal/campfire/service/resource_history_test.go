package service

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
)

type historyRuntime struct {
	calls   atomic.Int64
	failed  atomic.Bool
	started chan struct{}
	block   bool
}

func (*historyRuntime) Deploy(_ context.Context, _ string, input model.Deployment) (model.ConfigurationReceipt, error) {
	return model.ConfigurationReceipt{ServerID: input.ServerID, Revision: model.DeploymentHash(input)}, nil
}
func (r *historyRuntime) Action(ctx context.Context, _ string, q model.RuntimeRequest) (model.RuntimeStatus, error) {
	r.calls.Add(1)

	if r.block {
		select {
		case r.started <- struct{}{}:
		default:
		}

		<-ctx.Done()

		return model.RuntimeStatus{}, ctx.Err()
	}

	if r.failed.Load() {
		return model.RuntimeStatus{}, ErrDeploymentUnavailable
	}

	now := time.Now().Unix()

	return model.RuntimeStatus{ServerID: q.ServerID, Metrics: &model.ResourceUsage{ServerID: q.ServerID, State: "running", CPUPercent: new(float64(125)), MemoryBytes: new(int64(1024)), DiskBytes: new(int64(4096)), SampledAt: now, DiskSampledAt: now}}, nil
}

func TestResourceCollectionSharedAcrossReadersAndPersistsFailures(t *testing.T) {
	activity, _, _, owner := activityFixture(t)
	deployment := activity.lifecycle
	online := &activityConnectivity{}
	online.online.Store(true)
	deployment.Sparks.connectivity = online
	runtime := &historyRuntime{}

	deployment.History.metrics = runtime
	if err := deployment.History.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}

	before := runtime.calls.Load()

	for range 10 {
		snapshot, err := deployment.Monitoring(t.Context(), owner)
		if err != nil || len(snapshot.Servers) != 1 || snapshot.Servers[0].Usage.CPUPercent == nil || *snapshot.Servers[0].Usage.CPUPercent != 125 {
			t.Fatal("stored snapshot missing", snapshot, err)
		}

		if _, err := deployment.Metrics(t.Context(), "game"); err != nil {
			t.Fatal(err)
		}
	}

	if runtime.calls.Load() != before {
		t.Fatal("browser reads contacted the node")
	}

	blocked := owner
	blocked.APITokenID = 1
	blocked.TokenScopes = []model.PermissionID{"server.operate"}

	snapshot, err := deployment.Monitoring(t.Context(), blocked)
	if err != nil || len(snapshot.Servers) != 0 || len(snapshot.Sparks) != 0 {
		t.Fatal("API token scope leaked monitoring", snapshot, err)
	}

	runtime.failed.Store(true)

	if err := deployment.History.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}

	usage, err := deployment.Metrics(t.Context(), "game")
	if err != nil || usage.CPUPercent != nil || usage.MemoryBytes != nil || usage.ContainerError == "" {
		t.Fatal("node failure carried old usage forward", usage, err)
	}
}

func TestMonitoringPairsSamplesWithAppliedLimits(t *testing.T) {
	activity, db, _, owner := activityFixture(t)
	deployment := activity.lifecycle
	online := &activityConnectivity{}
	online.online.Store(true)
	deployment.Sparks.connectivity = online

	ctx := t.Context()
	saved := database.Server{CPULimit: 4, MemoryMB: 4096, DiskMB: 2048}

	if err := db.ORM().Model(&database.Server{}).Where("id = ?", "game").Updates(saved).Error; err != nil {
		t.Fatal(err)
	}

	active := &model.RunningResources{CPULimit: 2, MemoryMB: 2048, DiskMB: new(int64(0))}
	runtime := &notificationRuntime{
		usage: model.ResourceUsage{ServerID: "game", State: model.RuntimeStateRunning, CPUPercent: new(100.0), SampledAt: time.Now().Unix()},
	}
	deployment.History.metrics = runtime

	check := func(cpu float64, memory, disk int64) {
		t.Helper()

		if err := deployment.History.Collect(ctx); err != nil {
			t.Fatal(err)
		}

		snapshot, err := deployment.Monitoring(ctx, owner)
		if err != nil || len(snapshot.Servers) != 1 {
			t.Fatal(snapshot, err)
		}

		server := snapshot.Servers[0]
		if server.CPULimit != cpu || server.MemoryMB != memory || server.DiskMB != disk {
			t.Fatal("wrong usage limits", server)
		}

		if snapshot.Allocated.CPULimit != 4 || snapshot.Allocated.MemoryMB != 4096 || snapshot.Allocated.DiskMB != 2048 {
			t.Fatal("monitoring changed placement holds", snapshot.Allocated)
		}
	}

	status := model.RuntimeStatus{ServerID: "game", State: model.RuntimeStateRunning, RunningResources: active, RestartRequired: true}
	deployment.cacheStatus("previous-spark", status)
	check(4, 4096, 2048)
	deployment.cacheStatus("node", status)
	check(2, 2048, 0)

	// A metrics reply from the new container wins over a stale status poll.
	runtime.running = &model.RunningResources{CPULimit: 4, MemoryMB: 4096, DiskMB: new(int64(2048))}

	check(4, 4096, 2048)

	runtime.usage.State = model.RuntimeStateStopped
	runtime.running = nil

	check(4, 4096, 2048)
}

func TestResourceCollectionLeavesGapsDuringPowerTransitions(t *testing.T) {
	activity, _, _, owner := activityFixture(t)
	deployment := activity.lifecycle
	online := &activityConnectivity{}
	online.online.Store(true)
	deployment.Sparks.connectivity = online

	now := time.Now().Unix()
	runtime := &notificationRuntime{usage: model.ResourceUsage{
		ServerID: "game", StartedAt: now - 300, SampledAt: now, DiskSampledAt: now,
		CPUPercent: new(180.0), MemoryBytes: new(int64(1024)), DiskBytes: new(int64(4096)),
	}}
	deployment.History.metrics = runtime

	for _, phase := range []model.RuntimeState{model.RuntimeStateStarting, model.RuntimeStateStopping, model.RuntimeStateRestarting} {
		runtime.usage.State = phase

		if err := deployment.History.Collect(t.Context()); err != nil {
			t.Fatal(err)
		}

		snapshot, err := deployment.Monitoring(t.Context(), owner)
		if err != nil || len(snapshot.Servers) != 1 {
			t.Fatal(snapshot, err)
		}

		usage := snapshot.Servers[0].Usage
		if usage.State != phase || usage.StartedAt != now-300 || usage.SampledAt != now ||
			usage.CPUPercent != nil || usage.MemoryBytes != nil || usage.DiskBytes != nil {
			t.Fatalf("expected a measurement gap without losing lifecycle data during %s: %+v", phase, usage)
		}
	}
}

func TestMonitoringExposesStoredSparkTotalsWithoutServerAccess(t *testing.T) {
	activity, db, _, _ := activityFixture(t)
	deployment := activity.lifecycle
	online := &activityConnectivity{}
	online.online.Store(true)
	deployment.Sparks.connectivity = online
	runtime := &historyRuntime{}
	deployment.History.metrics = runtime

	if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(&database.Server{ID: "second", Name: "Second", SparkID: "node", EmberID: "ember", Image: "alpine:3.22", Variables: map[string]string{}, Ports: []model.ServerPort{}}).Error; err != nil {
		t.Fatal(err)
	}

	admin, err := activity.principal(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}

	// Node totals must not depend on a token's ability to list individual servers.
	admin.APITokenID = 1
	admin.TokenScopes = []model.PermissionID{"sparks.manage"}

	read := func() model.ResourceUsage {
		t.Helper()

		before := runtime.calls.Load()

		snapshot, readErr := deployment.Monitoring(t.Context(), admin)
		if readErr != nil || len(snapshot.Sparks) != 1 || len(snapshot.Servers) != 0 || runtime.calls.Load() != before {
			t.Fatal("node totals leaked servers or triggered sampling", snapshot, readErr)
		}

		return snapshot.Sparks[0].Usage
	}
	if usage := read(); usage.CPUPercent != nil || usage.MemoryBytes != nil || usage.DiskBytes != nil {
		t.Fatal("missing samples fabricated totals", usage)
	}

	if err := deployment.History.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}

	usage := read()
	if usage.CPUPercent == nil || *usage.CPUPercent != 250 || usage.MemoryBytes == nil || *usage.MemoryBytes != 2048 || usage.DiskBytes == nil || *usage.DiskBytes != 8192 {
		t.Fatal("incorrect stored fleet totals", usage)
	}

	online.online.Store(false)

	if usage := read(); usage.CPUPercent != nil || usage.ContainerError == "" {
		t.Fatal("disconnected node exposed old totals", usage)
	}

	online.online.Store(true)
	runtime.failed.Store(true)

	if err := deployment.History.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}

	if usage := read(); usage.CPUPercent != nil || usage.MemoryBytes != nil || usage.DiskBytes != nil {
		t.Fatal("failed sampling carried previous totals forward", usage)
	}
}

func TestResourceJobsCancelInFlightCollection(t *testing.T) {
	activity, _, _, _ := activityFixture(t)
	online := &activityConnectivity{}
	online.online.Store(true)
	activity.lifecycle.Sparks.connectivity = online
	runtime := &historyRuntime{block: true, started: make(chan struct{}, 1)}
	activity.lifecycle.History.metrics = runtime

	history := activity.lifecycle.History
	if err := history.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	select {
	case <-runtime.started:
	case <-time.After(time.Second):
		history.Close()
		t.Fatal("collector did not start without a browser")
	}

	done := make(chan struct{})

	go func() { history.Close(); close(done) }()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("history jobs did not stop")
	}
}

func TestResourceHistoryCompletedBuckets(t *testing.T) {
	activity, _, _, _ := activityFixture(t)
	history := activity.lifecycle.History
	ctx := t.Context()
	base := time.Now().Truncate(5 * time.Minute).Add(-time.Hour).Unix()

	// A later sample ensures both samples from the excluded bucket are compacted.
	for i, offset := range []int64{0, 310, 600, 680, 900} {
		at := base + offset
		usage := model.ResourceUsage{CPUPercent: new(float64(i + 1)), MemoryBytes: new(int64((i + 1) * 100))}
		server := database.ServerResourceSample{ServerID: "game", SparkID: "node", CollectedAt: at, ReceivedAt: at, Usage: usage}

		spark := database.SparkResourceSample{SparkID: "node", CollectedAt: at, ReceivedAt: at, Usage: usage}
		if err := history.Store.Save(ctx, []database.ServerResourceSample{server}, []database.SparkResourceSample{spark}); err != nil {
			t.Fatal(err)
		}
	}

	read := func(id string, to int64) model.ResourceHistory {
		t.Helper()

		h, err := history.History(ctx, id == "node", id, base+1, to, 2)
		if err != nil || h.From != base || h.To != base+600 || h.IntervalSeconds != 300 || len(h.Samples) != 2 {
			t.Fatalf("%s history ending at %d: %+v, %v", id, to, h, err)
		}

		for i, p := range h.Samples {
			if p.CollectedAt != base+int64(i)*300 || p.SampleCount != 1 || p.Usage.CPUPercent == nil || *p.Usage.CPUPercent != float64(i+1) || p.Usage.MemoryBytes == nil || *p.Usage.MemoryBytes != int64((i+1)*100) {
				t.Fatalf("%s bucket %d contains wrong measurements: %+v", id, i, p)
			}
		}

		return h
	}

	raw := make(map[string]model.ResourceHistory)
	for _, id := range []string{"game", "node"} {
		raw[id] = read(id, base+650)
	}

	if err := history.Store.Rollup(ctx, base+900); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"game", "node"} {
		exact, partial := read(id, base+600), read(id, base+650)
		if !reflect.DeepEqual(raw[id], partial) || !reflect.DeepEqual(exact, partial) {
			t.Fatalf("%s history changed across rollup or upper bounds: raw %+v, rolled %+v, exact %+v", id, raw[id], partial, exact)
		}
	}
}

func TestResourceHistoryToleratedFutureEnd(t *testing.T) {
	activity, _, _, _ := activityFixture(t)
	history := activity.lifecycle.History

	for {
		open := time.Now().Truncate(5 * time.Minute).Unix()
		next := open + 300

		at := database.ServerResourceSample{ServerID: "game", SparkID: "node", CollectedAt: open, ReceivedAt: open, Usage: model.ResourceUsage{CPUPercent: new(float64(25))}}
		if err := history.Store.Save(t.Context(), []database.ServerResourceSample{at}, nil); err != nil {
			t.Fatal(err)
		}

		current, err := history.History(t.Context(), false, "game", open, next, 1)
		if err != nil {
			t.Fatal(err)
		}

		future, err := history.History(t.Context(), false, "game", next, next, 1)
		if err != nil {
			t.Fatal(err)
		}

		if time.Now().Unix() >= next {
			continue // The bucket closed while querying; test the new open bucket.
		}

		for _, h := range []model.ResourceHistory{current, future} {
			if h.From != open || h.To != open || h.Samples == nil || len(h.Samples) != 0 {
				t.Fatalf("future end included open bucket: %+v", h)
			}
		}

		break
	}
}

func TestResourceHistoryValidationAndAge(t *testing.T) {
	activity, _, _, _ := activityFixture(t)

	history := activity.lifecycle.History
	for _, request := range []struct {
		from, to int64
		limit    int
	}{{-1, 1, 1}, {100, 99, 1}, {1, time.Now().Unix() + 3600, 1}, {1, 2, -1}, {1, 2, 1001}} {
		if _, err := history.History(t.Context(), false, "game", request.from, request.to, request.limit); err == nil {
			t.Fatal("invalid history query accepted", request)
		}
	}

	usage := ageResourceUsage(model.ResourceUsage{SampleAgeSeconds: 2, DiskAgeSeconds: 5}, 100, 150)
	if usage.SampleAgeSeconds != 52 || usage.DiskAgeSeconds != 55 {
		t.Fatal("persisted sample age reset on read", usage)
	}
}
