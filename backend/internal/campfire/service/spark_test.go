package service_test

import (
	"context"
	"path/filepath"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/service"
	"campfire/internal/shared/protocol"
)

type connectivity map[string]bool

func (c connectivity) Connected(id string) bool { return c[id] }

func (c connectivity) SparkFeatures(id string) (int, string, []string) {
	if !c[id] {
		return 0, "", nil
	}

	return protocol.ProtocolVersion, "test", []string{"server.lifecycle.v1"}
}

// A prior connectivity check could have seen a live peer, but the current
// session snapshot is empty. The report must use the snapshot alone.
type disconnectedSession struct{}

func (disconnectedSession) Connected(string) bool { return true }
func (disconnectedSession) SparkFeatureReport(string) (int, string, []string, []string) {
	return 0, "", nil, nil
}

func TestCalculatedConnectivity(t *testing.T) {
	ctx := context.Background()

	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = db.Close() }()

	store := repository.NewSparkRepository(db.ORM())
	connections := make(connectivity)
	sparks := service.NewSparkService(store, connections)

	spark, err := sparks.Create(ctx, service.CreateSparkInput{Name: "node"})
	if err != nil {
		t.Fatal(err)
	}

	if spark.Connected {
		t.Fatal("unconnected node reported connected")
	}

	disconnected, err := service.NewSparkService(store, disconnectedSession{}).Details(ctx, spark.ID)
	if err != nil || disconnected.Connected || len(disconnected.CapabilityReport) != len(protocol.SupportedCapabilities()) {
		t.Fatalf("missing session reported incorrectly: %+v %v", disconnected, err)
	}

	for _, row := range disconnected.CapabilityReport {
		if row.State != "unknown" {
			t.Fatalf("missing session reported %+v", row)
		}
	}

	connections[spark.ID] = true

	spark, err = sparks.Get(ctx, spark.ID)
	if err != nil || !spark.Connected || spark.Protocol != protocol.ProtocolVersion || len(spark.Capabilities) != 1 || spark.AgentVersion != "test" {
		t.Fatalf("live connection missing: %+v %v", spark, err)
	}

	stored, err := store.Get(ctx, spark.ID)
	if err != nil || stored.Connected || stored.Protocol != 0 || len(stored.Capabilities) != 0 {
		t.Fatalf("connection state persisted: %+v %v", stored, err)
	}

	list, err := sparks.List(ctx)
	if err != nil || len(list) != 1 || !list[0].Connected || list[0].CapabilityReport != nil || spark.CapabilityReport != nil {
		t.Fatalf("list must calculate connectivity: %+v %v", list, err)
	}

	disabled := true

	spark, err = sparks.Update(ctx, spark.ID, service.UpdateSparkInput{Disabled: &disabled})
	if err != nil || !spark.Disabled || spark.Connected {
		t.Fatalf("disabled node reported connected: %+v %v", spark, err)
	}

	disabled = false

	spark, err = sparks.Update(ctx, spark.ID, service.UpdateSparkInput{Disabled: &disabled})
	if err != nil || spark.Disabled || !spark.Connected {
		t.Fatalf("re-enabled state incorrect: %+v %v", spark, err)
	}

	connections[spark.ID] = false

	spark, err = sparks.Get(ctx, spark.ID)
	if err != nil || spark.Connected || spark.Protocol != 0 || len(spark.Capabilities) != 0 {
		t.Fatalf("disconnection not reflected: %+v %v", spark, err)
	}
}
