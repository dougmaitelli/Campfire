package themes

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestAppearanceNormalization(t *testing.T) {
	var c Catalog

	data, err := os.ReadFile("testdata/appearance.json")
	if err != nil {
		t.Fatal(err)
	}

	var fixture struct {
		Manifest Manifest          `json:"manifest"`
		Expected map[string]string `json:"expected"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}

	fixture.Manifest.Base = testBase(t)
	if err := c.Register("example.json", fixture.Manifest); err != nil {
		t.Fatal(err)
	}

	entry := c.Entries()[0]
	if entry.Version != 1 || entry.Appearance != nil || !reflect.DeepEqual(entry.Tokens, fixture.Expected) {
		t.Fatal(entry.Tokens)
	}

	if len(fixture.Manifest.Tokens) != 1 {
		t.Fatal("registration mutated the source tokens")
	}
}

func TestInvalidAppearanceIsNotPublished(t *testing.T) {
	base := testBase(t)

	for _, raw := range []string{`null`, `{"roles":null}`, `{"roles":{"button":{}}}`, `{"components":{".secret":{}}}`, `{"fonts":{"body":["url(https://example.org)","serif"]}}`, `{"fonts":{"monospace":["Arial","serif"]}}`, `{"fonts":{"headingWeight":401}}`, `{"roles":{"panel":{"hover":{}}}}`, `{"roles":{"control":{"border":{"width":-1}}}}`, `{"roles":{"control":{"border":{"style":"hidden"}}}}`, `{"roles":{"control":{"shadow":"0 0 0 1px red"}}}`, `{"roles":{"control":{"shadow":[{"x":0,"y":0,"blur":49,"spread":0,"color":"#000000"}]}}}`, `{"components":{"button":{"pressed":{"translateY":3}}}}`, `{"components":{"button":{"hover":{"background":"url(/image)"}}}}`, `{"roles":{"popup":{"radius":4.5}}}`} {
		var c Catalog

		err := c.Register("invalid.json", Manifest{Version: 1, Name: "Invalid", Base: base, Tokens: map[string]string{}, Appearance: json.RawMessage(raw)})
		if err == nil || len(c.Entries()) != 0 {
			t.Errorf("accepted invalid appearance: %s", raw)
		}
	}
}
