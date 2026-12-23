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

	// Server creation must be able to supply every value without a valid default.
	for _, variable := range e.Variables {
		if (variable.Hidden || !variable.Editable) && variable.ValidateValue(variable.Default) != nil {
			t.Errorf("Valheim requires %s but the server form cannot set it", variable.Name)
		}
	}

	encoded, err := json.Marshal(e.Installer)
	if err != nil || string(encoded) != `{"type":"steamcmd","app_id":896660}` {
		t.Fatal(string(encoded), err)
	}

	for _, raw := range []string{`{"type":"steamcmd"}`, `{"type":"steamcmd","app_id":-1}`, `{"type":"steamcmd","app_id":4294967296}`, `{"type":"steamcmd","app_id":"896660"}`, `{"type":"steamcmd","app_id":1,"script":""}`, `{"type":"steamcmd","app_id":1,"image":"custom"}`, `{"type":"other","app_id":1}`, `{"type":"steamcmd","app_id":1,"platform":"macos"}`, `{"type":"steamcmd","app_id":1,"platform":null}`, `{"image":"alpine","entrypoint":"sh","platform":"linux"}`} {
		var i Installer
		if err := json.Unmarshal([]byte(raw), &i); err == nil && i.validate() == nil {
			t.Error("accepted", raw)
		}
	}

	for _, platform := range []string{"linux", "windows"} {
		b, err := json.Marshal(Installer{Type: "steamcmd", AppID: 896660, Platform: platform})
		if err != nil {
			t.Fatal(err)
		}

		var i Installer
		if err := json.Unmarshal([]byte(`{"type":"steamcmd","app_id":896660,"platform":"`+platform+`"}`), &i); err != nil || i.validate() != nil {
			t.Fatal(i, err)
		}

		if platform == "linux" && (string(b) != string(encoded) || i.Platform != "") || platform == "windows" && (i.Platform != "windows" || string(b) != `{"type":"steamcmd","app_id":896660,"platform":"windows"}`) {
			t.Fatal(string(b), i)
		}
	}

	legacy := Installer{Image: "alpine", Entrypoint: "sh"}

	encoded, err = json.Marshal(legacy)
	if err != nil || string(encoded) != `{"image":"alpine","entrypoint":"sh","script":""}` {
		t.Fatal(string(encoded), err)
	}
}
