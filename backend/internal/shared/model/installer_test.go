package model

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSteamCMDInstallerDefinition(t *testing.T) {
	raw, err := os.ReadFile("../../../../config/embers/valheim-steamcmd.json")
	if err != nil {
		t.Fatal(err)
	}

	var e Ember
	if err = json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}

	if err = e.Validate(); err != nil {
		t.Fatal(err)
	}

	encoded, err := json.Marshal(e.Installer)
	if err != nil || string(encoded) != `{"type":"steamcmd","app_id":896660}` {
		t.Fatal(string(encoded), err)
	}

	for _, raw := range []string{`{"type":"steamcmd"}`, `{"type":"steamcmd","app_id":-1}`, `{"type":"steamcmd","app_id":4294967296}`, `{"type":"steamcmd","app_id":"896660"}`, `{"type":"steamcmd","app_id":1,"script":""}`, `{"type":"steamcmd","app_id":1,"image":"custom"}`, `{"type":"other","app_id":1}`} {
		var i Installer
		if err := json.Unmarshal([]byte(raw), &i); err == nil && i.validate() == nil {
			t.Error("accepted", raw)
		}
	}

	legacy := Installer{Image: "alpine", Entrypoint: "sh"}

	encoded, err = json.Marshal(legacy)
	if err != nil || string(encoded) != `{"image":"alpine","entrypoint":"sh","script":""}` {
		t.Fatal(string(encoded), err)
	}
}
