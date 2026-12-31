package model

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestEmberURLRevisionAndRoundTrip(t *testing.T) {
	const legacy = `{"id":"game","schema":2,"name":"Game","description":"artUrl","artUrl":"/logo.svg","updateUrl":"https://example.org/ember.json","images":{"art_url":"alpine:3.22","updateUrl":"alpine:edge"},"startup":"sleep 60","work_dir":"/data","user":"1000:1000","variables":null}`

	const revision = "974bdc5f970906a74ca2482698d2b19374b4875edc8e10dbaa8a1225ef184206"

	var ember Ember
	if err := json.Unmarshal([]byte(legacy), &ember); err != nil {
		t.Fatal(err)
	}

	if EmberHash(ember) != revision {
		t.Fatal("legacy definition changed revision")
	}

	data, err := json.Marshal(ember)
	if err != nil {
		t.Fatal(err)
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || string(fields["art_url"]) != `"/logo.svg"` || string(fields["update_url"]) != `"https://example.org/ember.json"` || fields["artUrl"] != nil || fields["updateUrl"] != nil {
		t.Fatal("noncanonical Ember JSON", string(data), err)
	}

	var current Ember
	if err := json.Unmarshal(data, &current); err != nil || !reflect.DeepEqual(ember, current) || EmberHash(current) != revision {
		t.Fatal("canonical round trip changed content or revision", err)
	}

	current.ArtURL = "/other.svg"
	if EmberHash(current) == revision {
		t.Fatal("artwork is part of the revision")
	}
}

func TestEmberURLDecoderRejectsAmbiguousAndInvalidInput(t *testing.T) {
	for _, data := range []string{
		`{"art_url":"","artUrl":"/other"}`,
		`{"updateUrl":null,"update_url":"https://example.org"}`,
		`{"artUrl":"/a","artUrl":"/b"}`,
		`{"update_url":"a","UPDATE_URL":"b"}`,
		`{"artUrl":true}`,
		`{"update_url":[]}`,
		`{"artUrl":"/a","ART_URL":"/b"}`,
	} {
		var ember Ember
		if err := json.Unmarshal([]byte(data), &ember); err == nil {
			t.Fatal("accepted invalid Ember JSON", data)
		}
	}
}

func TestEmberURLsInSparkBackupCommand(t *testing.T) {
	configuration, ember := deploymentSource()
	request := RuntimeRequest{
		ServerID: "game", Action: ServerActionBackup, OperationID: "backup",
		BackupOptions: BackupOptions{Mode: BackupModeFull, Definition: NewBackupDefinition(Server{ServerConfiguration: configuration}, ember), EmberRevision: EmberHash(ember)},
	}

	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	var oldSpark struct {
		Options struct {
			Definition struct {
				Ember map[string]json.RawMessage `json:"ember"`
			} `json:"definition"`
		} `json:"backup_options"`
	}
	if err := json.Unmarshal(data, &oldSpark); err != nil {
		t.Fatal(err)
	}

	fields := oldSpark.Options.Definition.Ember
	if string(fields["artUrl"]) != `"https://example.test/art.png"` || string(fields["updateUrl"]) != `"https://example.test/game.json"` || fields["art_url"] != nil || fields["update_url"] != nil {
		t.Fatal("server.backups.v4 command lost legacy URLs")
	}

	var current RuntimeRequest
	if err := json.Unmarshal(data, &current); err != nil || !reflect.DeepEqual(request, current) {
		t.Fatal("Spark backup command lost authoring or runtime data", err)
	}
}
