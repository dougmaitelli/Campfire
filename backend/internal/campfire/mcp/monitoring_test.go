package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"campfire/internal/shared/limits"
	"campfire/internal/shared/model"
)

func TestMetricsPreserveIndependentSamplesAndUnknowns(t *testing.T) {
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/v1/servers/game/metrics":
			_, _ = io.WriteString(w, `{"server_id":"game","state":"running","cpu_percent":125.5,"memory_bytes":0,"disk_bytes":null,"sampled_at":200,"sample_age_seconds":300,"disk_sampled_at":100,"disk_age_seconds":400,"disk_error":"PRIVATE_SENTINEL","disk_quota_error":"PRIVATE_SENTINEL","container_error":""}`)
		case "GET /api/v1/servers/unknown/metrics":
			_, _ = io.WriteString(w, `{"server_id":"unknown","state":"unknown","cpu_percent":null,"memory_bytes":null,"disk_bytes":null,"container_error":"PRIVATE_SENTINEL","disk_error":"PRIVATE_SENTINEL"}`)
		default:
			t.Errorf("unwanted metric request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	get := func(id string) model.ResourceUsageSummary {
		return resultObject[model.ResourceUsageSummary](t, callTool(t, client, "get_server_metrics", map[string]any{"server_id": id}))
	}

	got := get("game")
	if got.CPUPercent == nil || *got.CPUPercent != 125.5 || got.MemoryBytes == nil || *got.MemoryBytes != 0 || got.DiskBytes != nil || got.SampledAt != 200 || got.DiskSampledAt != 100 || got.SampleAgeSeconds != 300 || got.DiskAgeSeconds != 400 || got.HasContainerError || !got.HasDiskError || !got.HasDiskQuotaError {
		t.Fatalf("lost units, unavailable readings, diagnostic flags or ages: %+v", got)
	}

	got = get("unknown")
	if got.State != "unknown" || got.CPUPercent != nil || got.MemoryBytes != nil || got.DiskBytes != nil || !got.HasContainerError || !got.HasDiskError || got.SampledAt != 0 {
		t.Fatalf("fabricated measurements for an unknown server: %+v", got)
	}
}

func TestMonitoringHistoryPreservesAlignedWindowsAndCoverage(t *testing.T) {
	coverage := model.EmptyAvailabilityHistory(limits.DaySeconds)
	coverage.Points[1] = model.AvailabilityPoint{OnlineSeconds: 100, OfflineSeconds: 30}
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/v1/servers/game/metrics/history?from=1001&limit=1&to=1888":
			_, _ = io.WriteString(w, `{"from":900,"to":1800,"interval_seconds":900,"samples":[{"sample_count":1,"cpu_samples":1,"memory_samples":0,"cpu_peak":130,"memory_peak":null,"collected_at":900,"received_at":920,"cpu_limit":2,"memory_mb":512,"usage":{"cpu_percent":125.5,"memory_bytes":null,"disk_error":"PRIVATE_SENTINEL"}}]}`)
		case "GET /api/v1/servers/game/availability/history":
			_ = json.NewEncoder(w).Encode(coverage)
		case "GET /api/v1/servers/game/metrics/history?limit=1":
			_, _ = io.WriteString(w, `{"from":0,"to":600,"interval_seconds":300,"samples":[{},{}]}`)
		default:
			t.Errorf("unwanted history request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	history := resultObject[model.ResourceHistory](t, callTool(t, client, "get_server_metric_history", map[string]any{"server_id": "game", "from": 1001, "to": 1888, "limit": 1}))
	if history.From != 900 || history.To != 1800 || history.IntervalSeconds != 900 || len(history.Samples) != 1 {
		t.Fatalf("incorrect aligned time window: %+v", history)
	}

	sample := history.Samples[0]
	if sample.Usage.CPUPercent == nil || *sample.Usage.CPUPercent != 125.5 || sample.Usage.MemoryBytes != nil || sample.CPUPeak == nil || *sample.CPUPeak != 130 || sample.MemoryPeak != nil || sample.MemorySamples != 0 || sample.CPUSamples != 1 || sample.MemoryMB != 512 || sample.ReceivedAt != 920 {
		t.Fatalf("incorrect history sample: %+v", sample)
	}

	availability := resultObject[model.AvailabilityHistory](t, callTool(t, client, "get_server_availability_history", map[string]any{"server_id": "game"}))
	if availability.From != coverage.From || availability.To != coverage.To || availability.Interval != 300 || !slices.Equal(availability.Points, coverage.Points) {
		t.Fatal("unknown/partial coverage or completed window was lost")
	}

	for _, args := range []map[string]any{
		{"server_id": "game", "limit": 0}, {"server_id": "game", "limit": 1001}, {"server_id": "game", "from": -1},
		{"server_id": "game", "from": 100, "to": 99}, {"server_id": "game", "from": 1, "to": limits.MaxResourceRetentionDays*limits.DaySeconds + 2},
		{"server_id": "game", "limit": 1}, // panel ignored the requested bound
	} {
		if !callTool(t, client, "get_server_metric_history", args).IsError {
			t.Errorf("expected bounded history error for %+v", args)
		}
	}
}

func TestMonitoringFleetPagesRedactSparkAndGamePayloads(t *testing.T) {
	client := toolsClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/monitoring" || r.URL.Query().Get("page_size") != "1" {
			t.Errorf("unwanted fleet request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		switch r.URL.Query().Get("page") {
		case "2":
			_, _ = io.WriteString(w, `{"collected_at":200,"sample_interval_seconds":10,"allocated":{"memory_mb":3072,"ports":[{"bind_ip":"PRIVATE_SENTINEL"}]},"servers":{"pagination":{"page":2,"page_size":1,"total_items":2,"total_pages":2},"items":[{"id":"s2","name":"Game","spark_id":"n1","spark_name":"Node","memory_mb":1024,"received_at":110,"usage":{"server_id":"s2","state":"running","memory_bytes":512,"disk_bytes":null,"sample_age_seconds":90,"has_container_error":true},"game":{"updated_at":99,"state":{"players":0,"capacity":12,"fields":{"chat":"PRIVATE_SENTINEL"}},"secondary_fields":["PRIVATE_SENTINEL"]}}]},"sparks":{"pagination":{"page":2,"page_size":1,"total_items":3,"total_pages":3},"items":[{"id":"n2","disabled":true,"description":"PRIVATE_SENTINEL","allocated":{"cpu_limit":1.5},"usage":{"state":"unknown","has_disk_quota_error":true}}]}}`)
		case "3":
			_, _ = io.WriteString(w, `{"sample_interval_seconds":10,"servers":{"pagination":{"page":3,"page_size":1,"total_items":2,"total_pages":2},"items":[]},"sparks":{"pagination":{"page":3,"page_size":1,"total_items":3,"total_pages":3},"items":[{"id":"n3"}]}}`)
		default:
			t.Errorf("unexpected fleet page: %s", r.URL)
		}
	})

	type serverPage struct {
		ID         string                     `json:"id"`
		MemoryMB   int64                      `json:"memory_mb"`
		ReceivedAt int64                      `json:"received_at"`
		Usage      model.ResourceUsageSummary `json:"usage"`
		Game       monitoredGame              `json:"game"`
	}

	type sparkPage struct {
		ID        string                     `json:"id"`
		Disabled  bool                       `json:"disabled"`
		Allocated monitoringResources        `json:"allocated"`
		Usage     model.ResourceUsageSummary `json:"usage"`
	}

	type fleet struct {
		monitoringMetadata
		Servers pageResult[serverPage] `json:"servers"`
		Sparks  pageResult[sparkPage]  `json:"sparks"`
	}

	get := func(page int) fleet {
		return resultObject[fleet](t, callTool(t, client, "get_fleet_monitoring", map[string]any{"page": page, "page_size": 1}))
	}

	got := get(2)
	if got.Allocated.MemoryMB != 3072 || got.CollectedAt != 200 || got.Servers.Pagination.TotalItems != 2 || got.Sparks.Pagination.TotalItems != 3 || len(got.Servers.Items) != 1 || len(got.Sparks.Items) != 1 {
		t.Fatalf("bad fleet pages: %+v", got)
	}

	s := got.Servers.Items[0]
	if s.ID != "s2" || s.MemoryMB != 1024 || s.ReceivedAt != 110 || s.Usage.MemoryBytes == nil || *s.Usage.MemoryBytes != 512 || s.Usage.DiskBytes != nil || s.Usage.SampleAgeSeconds != 90 || !s.Usage.HasContainerError || s.Game.UpdatedAt != 99 || s.Game.State == nil || s.Game.State.Players == nil || *s.Game.State.Players != 0 || s.Game.State.Capacity == nil || *s.Game.State.Capacity != 12 {
		t.Fatalf("bad fleet server: %+v", s)
	}

	node := got.Sparks.Items[0]
	if node.ID != "n2" || !node.Disabled || node.Allocated.CPULimit != 1.5 || node.Usage.State != "unknown" || node.Usage.CPUPercent != nil || !node.Usage.HasDiskQuotaError || node.Usage.HasContainerError {
		t.Fatalf("bad fleet Spark: %+v", node)
	}

	last := get(3)
	if len(last.Servers.Items) != 0 || len(last.Sparks.Items) != 1 || last.Sparks.Items[0].ID != "n3" {
		t.Fatalf("server pagination hid the final Spark: %+v", last)
	}
}

func TestDetectedAlertsNeverExposeEvidence(t *testing.T) {
	client := toolsClientWithOptions(t, toolOptions{Console: true}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v1/servers/game/log-alerts" {
			t.Errorf("unwanted log alert request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		_, _ = io.WriteString(w, `[{"id":"a"},{"id":"b","severity":"warning","phase":"runtime","title":"Mod failed","message":"Review settings","detected_at":500,"line":"PRIVATE_SENTINEL","execution_id":"PRIVATE_SENTINEL","action":{"path":"PRIVATE_SENTINEL"}}]`)
	})

	page := resultObject[pageResult[detectedAlert]](t, callTool(t, client, "list_server_log_alerts", map[string]any{"server_id": "game", "page": 2, "page_size": 1}))
	if page.Pagination != (pageMetadata{2, 1, 2, 2}) || !slices.Equal(page.Items, []detectedAlert{{"b", "warning", "runtime", "Mod failed", "Review settings", 500}}) {
		t.Fatalf("incorrect alert page: %+v", page)
	}
}

func TestConsoleReturnsOnlyBoundedRecentTail(t *testing.T) {
	const complete = "first\nlast\n"

	lines := strings.Repeat("a\n", maxConsoleLines-1) + "latest\n"
	unicodeTail := strings.Repeat("界", maxConsoleBytes/3) // 8190 bytes
	logs := map[string]string{"complete": complete, "empty": "", "lines": "PRIVATE_SENTINEL\n" + lines, "bytes": "PRIVATE_SENTINEL" + "界" + unicodeTail}

	client := toolsClientWithOptions(t, toolOptions{Console: true}, func(w http.ResponseWriter, r *http.Request) {
		for id, text := range logs {
			if r.Method == http.MethodGet && r.URL.RequestURI() == "/api/v1/servers/"+id+"/console" {
				_ = json.NewEncoder(w).Encode(map[string]any{"server_id": id, "logs": text, "progress": "PRIVATE_SENTINEL", "error": "PRIVATE_SENTINEL"})
				return
			}
		}

		t.Errorf("unwanted console request: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusBadRequest)
	})
	for id, want := range map[string]string{"complete": complete, "empty": "", "lines": lines, "bytes": unicodeTail} {
		got := resultObject[consoleTailResult](t, callTool(t, client, "get_server_console", map[string]any{"server_id": id}))
		if got.Tail != want || got.Truncated != (len(logs[id]) > len(want)) || !utf8.ValidString(got.Tail) {
			t.Errorf("%s: incorrect recent tail (%d bytes, truncated %t)", id, len(got.Tail), got.Truncated)
		}
	}

	if !callTool(t, client, "get_server_console", map[string]any{"server_id": "game", "command": "stop"}).IsError {
		t.Fatal("console read accepted a command")
	}
}
