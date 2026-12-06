package protocol

import (
	"campfire/internal/shared/model"
	"testing"
)

func TestCapabilityReport(t *testing.T) {
	report := CapabilityReport(true, []string{CapabilityBackups}, []string{"server.configure.v1", "server.configure.v2", "server.configure.v20", "server.configure.v02", "server.backups.v2", CapabilityBackups, "server.files.v10", "future.v1"})
	if len(report) != len(SupportedCapabilities()) {
		t.Fatal("report length", len(report))
	}

	byID := map[string]model.SparkCapability{}
	for _, row := range report {
		byID[row.ID] = row
	}

	for _, want := range []model.SparkCapability{
		{ID: CapabilityConfigure, State: "outdated", SupportedVersion: 2, LatestVersion: 3},
		{ID: CapabilityBackups, State: "available", SupportedVersion: 4},
		{ID: CapabilityFiles, State: "unavailable", LatestVersion: 2},
	} {
		if got := byID[want.ID]; got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}

	for _, row := range CapabilityReport(false, SupportedCapabilities(), SupportedCapabilities()) {
		if row.State != "unknown" || row.SupportedVersion != 0 || row.LatestVersion < 1 {
			t.Errorf("offline row: %+v", row)
		}
	}
}
