package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

func TestMonitoringFreshnessWindows(t *testing.T) {
	f := newAccessFixture(t)

	const interval = 17

	f.history.Interval = interval * time.Second

	for _, path := range []string{"/api/v1/monitoring", "/api/v1/monitoring?page=1&page_size=1"} {
		response := request(f.admin, "GET", path, "")
		if response.Code != http.StatusOK {
			t.Fatal(path, response.Code, response.Body)
		}

		var windows struct {
			Sample int64 `json:"sample_fresh_for_seconds"`
			Disk   int64 `json:"disk_fresh_for_seconds"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &windows); err != nil {
			t.Fatal(err)
		}

		if windows.Sample != limits.SampleFreshSeconds(interval) || windows.Disk != limits.DiskFreshSeconds(interval) {
			t.Errorf("%s: unexpected freshness windows: %+v", path, windows)
		}
	}
}

func TestMonitoringReadsStoredSamplesAndRevokesAccess(t *testing.T) {
	f := newAccessFixture(t)
	user, member := f.user("monitor", database.UserRole)
	_, _, input := serverFixture(t, f.admin)

	response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))
	if response.Code != http.StatusCreated {
		t.Fatal(response.Code, response.Body)
	}

	var server model.Server
	if err := json.Unmarshal(response.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}

	endpoint := "/api/v1/servers/" + server.ID
	end := time.Now().Truncate(5 * time.Minute).Unix()
	at := end - 600

	past := database.SparkResourceSample{SparkID: server.SparkID, CollectedAt: at, ReceivedAt: at, Usage: model.ResourceUsage{CPUPercent: new(float64(50)), MemoryBytes: new(int64(512))}}
	if err := f.history.Store.Save(t.Context(), nil, []database.SparkResourceSample{past}); err != nil {
		t.Fatal(err)
	}

	f.runtime.metrics = func(q model.RuntimeRequest) (model.RuntimeStatus, error) {
		if q.Action != "metrics" || q.OperationID != "" {
			t.Fatal("metrics became a lifecycle operation", q)
		}

		return model.RuntimeStatus{ServerID: q.ServerID, Metrics: &model.ResourceUsage{ServerID: q.ServerID, State: "running", CPUPercent: new(float64(125)), MemoryBytes: new(int64(1024)), DiskBytes: new(int64(4096)), SampledAt: 1, DiskSampledAt: 1}}, nil
	}
	if err := f.history.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}

	before := f.runtime.calls.Load()

	expectAccess(t, member, "GET", endpoint+"/metrics", "", http.StatusNotFound)
	expectAccess(t, member, "GET", "/api/v1/monitoring", "", http.StatusOK)

	if f.runtime.calls.Load() != before {
		t.Fatal("inaccessible server was sampled")
	}

	expectAccess(t, f.admin, "POST", endpoint+"/members", `{"username":"monitor","role_id":5}`, http.StatusOK)

	response = request(member, "GET", "/api/v1/monitoring", "")

	var snapshot service.MonitoringSnapshot

	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body)
	}

	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}

	if snapshot.DiskFreshForSeconds != 120 {
		t.Fatal("unexpected disk freshness window", snapshot.DiskFreshForSeconds)
	}

	if len(snapshot.Servers) != 1 || len(snapshot.Sparks) != 0 || snapshot.Servers[0].Usage.CPUPercent == nil || *snapshot.Servers[0].Usage.CPUPercent != 125 {
		t.Fatal("incorrect authorized monitoring snapshot", response.Body)
	}

	expectAccess(t, member, "GET", endpoint+"/metrics", "", http.StatusOK)
	response = request(member, "GET", endpoint+"/availability/history", "")

	var uptime model.AvailabilityHistory
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &uptime) != nil || uptime.To-uptime.From != limits.DaySeconds || len(uptime.Points) != model.AvailabilityHistoryPoints {
		t.Fatal("missing 24h history for unpublished server", response.Code, response.Body)
	}

	for _, point := range uptime.Points {
		if point.OnlineSeconds != 0 || point.OfflineSeconds != 0 {
			t.Fatal("missing availability was not unknown", point)
		}
	}

	expectAccess(t, member, "GET", endpoint+"/metrics/history", "", http.StatusOK)
	expectAccess(t, member, "GET", endpoint+"/metrics/history?limit=1001", "", http.StatusBadRequest)
	expectAccess(t, member, "GET", "/api/v1/sparks/"+server.SparkID+"/metrics/history", "", http.StatusForbidden)
	sparkHistory := "/api/v1/sparks/" + server.SparkID + "/metrics/history"
	response = request(f.admin, "GET", fmt.Sprintf("%s?from=%d&to=%d", sparkHistory, at, end), "")

	var history model.ResourceHistory
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &history) != nil || len(history.Samples) != 1 || history.Samples[0].Usage.CPUPercent == nil || *history.Samples[0].Usage.CPUPercent != 50 || history.Samples[0].Usage.MemoryBytes == nil || *history.Samples[0].Usage.MemoryBytes != 512 {
		t.Fatal("Spark aggregate history missing", response.Code, response.Body)
	}

	var payload struct {
		Samples []map[string]json.RawMessage `json:"samples"`
	}

	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}

	point := payload.Samples[0]
	for key := range point {
		if strings.HasPrefix(key, "disk_") {
			t.Fatal("history still exposes disk aggregates", key)
		}
	}

	var usage map[string]json.RawMessage
	if err := json.Unmarshal(point["usage"], &usage); err != nil {
		t.Fatal(err)
	}

	if len(usage) != 2 || usage["memory_bytes"] == nil {
		t.Fatal("history must contain only CPU and memory measurements", usage)
	}

	response = request(f.admin, "GET", fmt.Sprintf("%s?from=%d&to=%d", sparkHistory, at, at+1), "")

	history = model.ResourceHistory{}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &history) != nil || history.From != at || history.To != at || history.Samples == nil || len(history.Samples) != 0 {
		t.Fatal("partial bucket must serialize as an empty sample array", response.Code, response.Body)
	}

	if f.runtime.calls.Load() != before {
		t.Fatal("authorized metrics and history reads sampled the node")
	}

	expectAccess(t, f.admin, "DELETE", endpoint+"/members/"+fmt.Sprint(user.ID), "", http.StatusNoContent)
	before = f.runtime.calls.Load()

	expectAccess(t, member, "GET", endpoint+"/metrics", "", http.StatusNotFound)
	expectAccess(t, member, "GET", "/api/v1/monitoring", "", http.StatusOK)

	if f.runtime.calls.Load() != before {
		t.Fatal("revoked member reached Spark")
	}

	expectAccess(t, member, "GET", endpoint+"/metrics/history", "", http.StatusNotFound)
	expectAccess(t, member, "GET", endpoint+"/availability/history", "", http.StatusNotFound)

	f.runtime.metrics = nil
	if err := f.history.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}

	response = request(f.admin, "GET", "/api/v1/monitoring", "")
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}

	if response.Code != http.StatusOK || len(snapshot.Servers) != 1 || len(snapshot.Sparks) != 1 || snapshot.Servers[0].Usage.CPUPercent != nil || snapshot.Servers[0].Usage.ContainerError == "" {
		t.Fatal("unsupported Spark fabricated usage", response.Body)
	}

	expectAccess(t, f.admin, "GET", endpoint+"/metrics", "", http.StatusOK)
}

func TestMonitoringPageProjectsLargeFleetAndCountsOnlyVisibleReservations(t *testing.T) {
	f := newAccessFixture(t)
	_, member := f.user("monitor", database.UserRole)
	spark, _, input := serverFixture(t, f.admin)
	create := func() string {
		t.Helper()
		response := request(f.admin, "POST", "/api/v1/servers", configJSON(t, input))

		var server model.Server
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &server) != nil {
			t.Fatal(response.Code, response.Body)
		}

		return server.ID
	}
	visible := create()
	input.Name = "Other server"
	input.Ports[0].HostPort++

	create()
	expectAccess(t, f.admin, "POST", "/api/v1/servers/"+visible+"/members", `{"username":"monitor","role_id":5}`, http.StatusOK)

	if err := f.db.ORM().Model(&database.Spark{}).Where("id = ?", spark.ID).Update("description", strings.Repeat("private diagnostic", 70000)).Error; err != nil {
		t.Fatal(err)
	}

	const path = "/api/v1/monitoring"

	full := request(f.admin, "GET", path, "")
	if full.Code != http.StatusOK || full.Body.Len() <= 1<<20 {
		t.Fatalf("unpaged response: status %d, bytes %d", full.Code, full.Body.Len())
	}

	get := func(h http.Handler, page int) service.MonitoringPage {
		t.Helper()

		response := request(h, "GET", fmt.Sprintf("%s?page=%d&page_size=1", path, page), "")
		if response.Code != http.StatusOK || response.Body.Len() > 8192 || strings.Contains(response.Body.String(), "port_allocations") || strings.Contains(response.Body.String(), "private diagnostic") {
			t.Fatalf("page: status %d, bytes %d", response.Code, response.Body.Len())
		}

		for _, field := range []string{`"container_error":`, `"disk_error":`, `"disk_quota_error":`} {
			if strings.Contains(response.Body.String(), field) {
				t.Fatalf("compact monitoring response exposes diagnostic field %s", field)
			}
		}

		var out service.MonitoringPage
		if err := json.Unmarshal(response.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}

		return out
	}

	admin := get(f.admin, 1)
	if admin.DiskFreshForSeconds != 120 {
		t.Fatal("unexpected paged disk freshness window", admin.DiskFreshForSeconds)
	}

	if len(admin.Servers.Items) != 1 || admin.Servers.Pagination.TotalItems != 2 || admin.Sparks == nil || admin.Sparks.Pagination.TotalItems != 1 || len(admin.Sparks.Items) != 1 || admin.Sparks.Items[0].ID != spark.ID || admin.Allocated.MemoryMB != 2048 || admin.Sparks.Items[0].Allocated.MemoryMB != 2048 {
		t.Fatalf("privileged totals/placement: %+v", admin)
	}

	for _, usage := range []model.ResourceUsageSummary{admin.Servers.Items[0].Usage, admin.Sparks.Items[0].Usage} {
		if !usage.HasContainerError || !usage.HasDiskError || usage.HasDiskQuotaError || usage.MemoryBytes != nil {
			t.Fatalf("incorrect summary for missing sample: %+v", usage)
		}
	}

	last := get(f.admin, 2)
	if len(last.Servers.Items) != 1 || last.Servers.Items[0].ID == admin.Servers.Items[0].ID || last.Sparks == nil || len(last.Sparks.Items) != 0 || last.Sparks.Pagination.TotalPages != 1 || last.Allocated.MemoryMB != 2048 {
		t.Fatalf("independent page boundaries: %+v", last)
	}

	own := get(member, 1)
	if own.Sparks != nil || own.Servers.Pagination.TotalItems != 1 || len(own.Servers.Items) != 1 || own.Servers.Items[0].ID != visible || own.Allocated.MemoryMB != 1024 {
		t.Fatalf("member snapshot escaped server scope: %+v", own)
	}
}
