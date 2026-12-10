package serverview

import (
	"maps"
	"testing"

	"campfire/internal/shared/model"
)

func TestVisibleRedactsExecutionInputs(t *testing.T) {
	ember := model.Ember{ID: "ember", Schema: 1, Name: "Game", Images: map[string]string{"Game": "game:one"}, Startup: "sleep {{DELAY}}", WorkDir: "/data", User: "1000", Variables: []model.Variable{{Name: "DELAY", Default: "60", Editable: true}, {Name: "PRIVATE_FLAG", Hidden: true, Editable: true}}}
	server := model.Server{ID: "server", ServerConfiguration: model.ServerConfiguration{EmberID: ember.ID, SparkID: "spark", Name: "Server", Image: "game:one", Variables: map[string]string{"DELAY": "30", "PRIVATE_FLAG": "one"}, CPULimit: 1, MemoryMB: 128, DiskMB: 1024}}

	deployment, err := model.NewDeployment(server.ID, server.ServerConfiguration, ember)
	if err != nil {
		t.Fatal(err)
	}

	server.EmberHash = model.DeploymentHash(deployment)

	view := Visible(server, ember)
	if view.EmberHash != model.EmberHash(ember) || view.EmberHash == server.EmberHash {
		t.Fatal("public view exposed an execution fingerprint")
	}

	if !maps.Equal(view.Variables, map[string]string{"DELAY": "30"}) {
		t.Fatal("public view did not return only the readable variable")
	}
}

func TestVisibleConsoleCapability(t *testing.T) {
	enabled, disabled := true, false
	for _, capability := range []*bool{nil, &enabled, &disabled} {
		want := capability == nil || *capability

		server := model.Server{ConsoleCommands: !want}
		if Visible(server, model.Ember{Schema: 2, ConsoleCommands: capability}).ConsoleCommands != want {
			t.Errorf("projected console capability should be %t", want)
		}
	}
}
