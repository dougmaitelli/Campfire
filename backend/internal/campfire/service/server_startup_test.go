package service

import (
	"maps"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
)

func TestServerStartupSelectionSurvivesUpdatesAndRejectsRemovedKeys(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Deployment

	ember, err := d.Embers.Get(t.Context(), f.server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	ember.Startup = ""

	ember.StartupCommands = map[string]string{"Normal": "sleep 3600", "Debug": "echo debug; sleep 3600"}
	if _, err := d.Embers.Replace(t.Context(), ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	input := f.server.ServerConfiguration
	if _, err := d.Servers.ApplyEmber(t.Context(), f.server.ID, ember.ID, input); err == nil {
		t.Fatal("multiple commands did not require a selection")
	}

	input.StartupCommand = "Debug"

	server, err := d.Servers.ApplyEmber(t.Context(), f.server.ID, ember.ID, input)
	if err != nil || server.StartupCommand != "Debug" {
		t.Fatal("selection was not persisted", server, err)
	}

	input.StartupCommand = "missing"
	if _, err := d.Servers.Update(t.Context(), server.ID, input); err == nil {
		t.Fatal("invalid selection was saved")
	}

	input = server.ServerConfiguration
	ember.StartupCommands = maps.Clone(ember.StartupCommands)

	ember.StartupCommands["Debug"] = "echo new-debug; sleep 3600"
	if _, err := d.Embers.Replace(t.Context(), ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Sync(t.Context(), server.ID); err != nil {
		t.Fatal("compatible command text update did not synchronize", err)
	}

	server, err = d.Servers.Get(t.Context(), server.ID)
	if err != nil || server.StartupCommand != "Debug" || server.EmberReviewRequired {
		t.Fatal("changed command text lost its selected key", server, err)
	}

	delete(ember.StartupCommands, "Debug")

	if _, err := d.Embers.Replace(t.Context(), ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Servers.ApplyEmber(t.Context(), server.ID, ember.ID, input); err == nil {
		t.Fatal("removed command silently switched variants")
	}

	input.StartupCommand = "Normal"
	if _, err := d.Servers.ApplyEmber(t.Context(), server.ID, ember.ID, input); err != nil {
		t.Fatal("explicit replacement selection failed", err)
	}
}

func TestCreateServerWithoutPortsOrSparkAllocations(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Deployment

	ember, err := d.Embers.Import(t.Context(), model.Ember{Schema: 1, Name: "Tunnel game", Images: map[string]string{"Game": "alpine:3.22"}, Startup: "sleep 3600", WorkDir: "/data", User: "1000", RequiredPorts: []model.RequiredPort{{Container: 25565, Protocol: "tcp"}}})
	if err != nil {
		t.Fatal(err)
	}

	if err := f.db.ORM().Model(&database.Spark{}).Where("id = ?", "target").Update("port_allocations", "[]").Error; err != nil {
		t.Fatal(err)
	}

	input := f.server.ServerConfiguration
	input.Name, input.SparkID, input.EmberID, input.Ports = "Tunnel", "target", ember.ID, nil

	server, err := d.Servers.Create(t.Context(), input)
	if err != nil || server.Ports == nil || len(server.Ports) != 0 {
		t.Fatal("server without published ports was rejected", server, err)
	}
}

func TestEmberNormalizesScriptLineEndings(t *testing.T) {
	const (
		script = "echo first\r\n\n  echo second\r\n"
		want   = "echo first\n\n  echo second\n"
	)

	embers := newTransferFixture(t).service.Deployment.Embers

	ember, err := embers.Import(t.Context(), model.Ember{
		Schema: 1, Name: "Game", Images: map[string]string{"Game": "alpine:3.22"},
		WorkDir: "/data", User: "1000", Startup: script,
		Installer: &model.Installer{Image: "alpine:3.22", Entrypoint: "sh", Script: script},
	})
	if err != nil || ember.Startup != want || ember.Installer == nil || ember.Installer.Script != want {
		t.Fatal("unexpected imported script line endings", ember, err)
	}

	ember.Startup = ""

	ember.StartupCommands = map[string]string{"Normal": script, "Debug": "set -x\r\n" + script}
	if _, err := embers.Replace(t.Context(), ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	saved, err := embers.Get(t.Context(), ember.ID)
	if err != nil || saved.StartupCommands["Normal"] != want || saved.StartupCommands["Debug"] != "set -x\n"+want {
		t.Fatal("unexpected saved startup commands", saved.StartupCommands, err)
	}
}

func TestCreateServerWithCustomStartupAndReset(t *testing.T) {
	f := newTransferFixture(t)
	servers := f.service.Deployment.Servers
	input := f.server.ServerConfiguration
	input.Name, input.SparkID = "Custom startup", "target"
	input.StartupOverride = "echo custom\r\nsleep 42\n"

	server, err := servers.Create(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}

	saved, err := servers.Get(t.Context(), server.ID)
	if err != nil || saved.StartupOverride != "echo custom\nsleep 42\n" {
		t.Fatal("custom command was not persisted", saved, err)
	}

	input.StartupOverride = ""
	if _, err := servers.Update(t.Context(), server.ID, input); err != nil {
		t.Fatal(err)
	}

	saved, err = servers.Get(t.Context(), server.ID)
	if err != nil || saved.StartupOverride != "" {
		t.Fatal("reset did not clear the custom command", saved, err)
	}

	input.StartupOverride = "echo {{UNKNOWN_STARTUP_VARIABLE}}"
	if _, err := servers.Update(t.Context(), server.ID, input); err == nil {
		t.Fatal("unknown custom startup variable accepted")
	}
}

func TestCreateServerNormalizesSingleNamedStartup(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Deployment
	ember := model.Ember{Schema: 1, Name: "Named game", Images: map[string]string{"Game": "alpine:3.22"}, StartupCommands: map[string]string{"Normal": "sleep 3600"}, WorkDir: "/data", User: "1000"}

	ember, err := d.Embers.Import(t.Context(), ember)
	if err != nil {
		t.Fatal(err)
	}

	input := f.server.ServerConfiguration
	input.Name, input.SparkID, input.EmberID = "Named", "target", ember.ID

	server, err := d.Servers.Create(t.Context(), input)
	if err != nil || server.StartupCommand != "Normal" {
		t.Fatal("single command key was not saved", server, err)
	}
}

func TestServersChooseDifferentCommandsFromSameEmber(t *testing.T) {
	f := newTransferFixture(t)
	d := f.service.Deployment

	ember, err := d.Embers.Import(t.Context(), model.Ember{Schema: 1, Name: "Named game", Images: map[string]string{"Game": "alpine:3.22"}, StartupCommands: map[string]string{"Normal": "sleep 3600", "Debug": "echo debug; sleep 3600"}, WorkDir: "/data", User: "1000"})
	if err != nil {
		t.Fatal(err)
	}

	input := f.server.ServerConfiguration

	input.SparkID, input.EmberID, input.MemoryMB = "target", ember.ID, 64
	for i, command := range []string{"Normal", "Debug"} {
		input.Name, input.StartupCommand = command, command
		input.Ports = []model.ServerPort{{BindIP: "0.0.0.0", HostPort: 25565 + i, ContainerPort: 25565, Protocol: "tcp"}}

		server, err := d.Servers.Create(t.Context(), input)
		if err != nil || server.StartupCommand != command {
			t.Fatal("servers did not retain independent selections", server, err)
		}
	}
}
