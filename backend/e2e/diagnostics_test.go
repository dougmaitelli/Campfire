//go:build e2e && !production

package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"campfire/internal/campfire/service"
)

func TestSparkDiagnosticsUsesLiveProbeClock(t *testing.T) {
	_, host := newResetRunner(t, normalProfile)
	client := loginClient(t, host, "admin")

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, host.URL+"/api/v1/sparks/mock-europe/diagnostics", nil)
	if err != nil {
		t.Fatal(err)
	}

	before := time.Now().UnixMilli()

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = resp.Body.Close() }()

	var probe service.SparkProbe
	if err := json.NewDecoder(resp.Body).Decode(&probe); err != nil {
		t.Fatal(err)
	}

	after := time.Now().UnixMilli()

	if resp.StatusCode != http.StatusOK || probe.Status != "connected" || probe.Live == nil {
		t.Fatalf("live diagnostics unavailable: HTTP %d, %+v", resp.StatusCode, probe)
	}

	if probe.Live.ClockMS < before || probe.Live.ClockMS > after || probe.ClockOffsetMS < before-after || probe.ClockOffsetMS > after-before {
		t.Fatalf("probe clock %d outside request [%d, %d] or inconsistent offset %d", probe.Live.ClockMS, before, after, probe.ClockOffsetMS)
	}
}
