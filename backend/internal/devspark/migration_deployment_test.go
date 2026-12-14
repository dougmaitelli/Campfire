//go:build !production

package devspark

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
	"campfire/internal/spark/agent"
)

// Spell out the historical wire format independently of today's Go types.
func authoringSnapshot(spark, override string) string {
	return fmt.Sprintf(`{"server_id":"world","configuration":{
		"spark_id":%q,"ember_id":"game","image":"alpine:latest","memory_mb":512,"cpu_limit":1,
		"startup_command":"Modded","startup_override":%q,"variables":{"SAVE":"custom"}},
		"ember":{"schema":1,"id":"game","name":"Game","images":{"default":"alpine:latest"},
		"startup_commands":{"Default":"./default","Modded":"./modded {{SAVE}}"},
		"work_dir":"/home/container","user":"1000:1000","variables":[{"name":"SAVE"}],
		"required_ports":[{"container":25565,"protocol":"tcp"}]}}`, spark, override)
}

func checkSavedStartup(t *testing.T, root, spark, want string) {
	t.Helper()

	store := agent.ConfigurationStore{Directory: filepath.Join(root, "nodes", spark, "servers")}

	d, err := store.Deployment(spark, "world")
	if err != nil {
		t.Fatal(err)
	}

	if d.Ember.Startup != want || d.Configuration.Variables["SAVE"] != "custom" || d.Configuration.Variables["SERVER_PORT"] != "25565" {
		t.Fatalf("%s: startup %q, variables %v", spark, d.Ember.Startup, d.Configuration.Variables)
	}
}

func TestMigrationPreservesSavedAuthoringDeployments(t *testing.T) {
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "source", "target")
	insertLegacyRows(t, db)

	if err := db.ORM().Exec(`INSERT INTO runtime_records (server_id,spark_id,deployment,state) VALUES ('world','source',?,'stopped')`, authoringSnapshot("source", "")).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec(`INSERT INTO transfer_deployments (server_id,spark_id,deployment) VALUES ('world','target',?)`, authoringSnapshot("target", "./target {{SAVE}}")).Error; err != nil {
		t.Fatal(err)
	}

	// Desired settings changed after delivery. Neither side of the move
	// should acquire this undelivered command, or reset the panel's choice.
	const pending = "./edited-in-panel"

	ember := database.Ember{ID: "game", Name: "Game", Definition: model.Ember{ID: "game", Schema: 1, Name: "Game", Images: map[string]string{"default": "alpine:latest"}, Startup: "./new-default", WorkDir: "/home/container", User: "1000"}}

	server := database.Server{ID: "world", SparkID: "source", EmberID: ember.ID, Name: "World", Image: "alpine:latest", MemoryMB: 512, CPULimit: 1, StartupOverride: pending, Variables: map[string]string{}, Ports: []model.ServerPort{}}
	if err := db.ORM().Create(&ember).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(&server).Error; err != nil {
		t.Fatal(err)
	}

	r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}

	reopenRuntime(t, r)
	checkSavedStartup(t, root, "source", "./modded {{SAVE}}")
	checkSavedStartup(t, root, "target", "./target {{SAVE}}")

	var current database.Server
	if err := db.ORM().Take(&current, "id = ?", "world").Error; err != nil {
		t.Fatal(err)
	}

	if current.StartupOverride != pending {
		t.Fatalf("migration overwrote pending startup: %q", current.StartupOverride)
	}
}

func TestMigrationKeepsUnresolvableAuthoringSnapshot(t *testing.T) {
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "source")
	insertLegacyRows(t, db)

	broken := strings.Replace(authoringSnapshot("source", ""), `"startup_command":"Modded"`, `"startup_command":"Missing"`, 1)
	if err := db.ORM().Exec(`INSERT INTO runtime_records (server_id,spark_id,deployment,state) VALUES ('world','source',?,'stopped')`, broken).Error; err != nil {
		t.Fatal(err)
	}

	if r, err := Open(t.Context(), db.ORM(), Options{Directory: root}); err == nil {
		r.Close()
		t.Fatal("retired a snapshot with an unknown startup command")
	}

	var retained string
	if err := db.ORM().Raw(`SELECT deployment FROM runtime_records WHERE server_id='world'`).Scan(&retained).Error; err != nil {
		t.Fatal(err)
	}

	if retained != broken {
		t.Fatal("original deployment unavailable for repair")
	}
}

func TestMigrationPreservesFrozenAuthoringDeploymentAfterCutover(t *testing.T) {
	db, root := legacyDB(t)
	registerTestSparks(t, db.ORM(), "source", "target")

	// After activation the only live row belongs to the destination. The
	// original delivered settings survive only in the source's frozen export.
	payload := []byte(fmt.Sprintf(`{"Runtime":{"ServerID":"world","SparkID":"source","State":"stopped","Deployment":%s,"Files":{"save":"before move"}}}`, authoringSnapshot("source", "./frozen")))
	source := transferRecord{ID: "move", ServerID: "world", SparkID: "source", State: model.JobStateReady, Data: payload, Size: int64(len(payload)), Digest: fmt.Sprintf("%x", sha256.Sum256(payload))}
	target := transferRecord{ID: source.ID, ServerID: source.ServerID, SparkID: "target", State: model.JobStateActive, Size: source.Size, Digest: source.Digest}
	insertLegacyRows(t, db, &source, &target)

	if err := db.ORM().Exec(`INSERT INTO runtime_records (server_id,spark_id,deployment,state,files) VALUES ('world','target',?,'stopped','{"save":"after move"}')`, authoringSnapshot("target", "./after-move")).Error; err != nil {
		t.Fatal(err)
	}

	r, err := Open(t.Context(), db.ORM(), Options{Directory: root})
	if err != nil {
		t.Fatal(err)
	}

	r = reopenRuntime(t, r)
	checkSavedStartup(t, root, "source", "./frozen")
	checkSavedStartup(t, root, "target", "./after-move")

	if got := fileOn(t, r, "target", model.FileOperationRead, model.FileRequest{ServerID: "world", Path: "save"}); string(got.Data) != "after move" {
		t.Fatalf("active data overwritten by frozen export: %q", got.Data)
	}
}
