package model

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestEmberNormalization(t *testing.T) {
	data, err := os.ReadFile("testdata/ember_normalization.json")
	if err != nil {
		t.Fatal(err)
	}

	var cases []struct {
		Name     string `json:"name"`
		Input    Ember  `json:"input"`
		Expected Ember  `json:"expected"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}

	if len(cases) == 0 {
		t.Fatal("no Ember normalization examples")
	}

	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			before := tc.Input
			before.RequiredPorts = slices.Clone(tc.Input.RequiredPorts)

			got := tc.Input.Normalized()
			if got.Schema != CurrentEmberSchema || !reflect.DeepEqual(got, tc.Expected) {
				t.Fatalf("got schema %d ports %+v, want schema %d ports %+v", got.Schema, got.RequiredPorts, tc.Expected.Schema, tc.Expected.RequiredPorts)
			}

			if !reflect.DeepEqual(tc.Input, before) {
				t.Fatal("normalization mutated its input")
			}

			if !reflect.DeepEqual(got.Normalized(), tc.Expected) {
				t.Fatal("normalization is not idempotent")
			}

			ports := tc.Expected.RequiredPorts
			index := slices.IndexFunc(ports, func(p RequiredPort) bool { return p.Primary })

			var wantPort RequiredPort

			wantOK := index >= 0
			if wantOK {
				wantPort = ports[index]
			}

			port, ok := got.PrimaryPort()
			if port != wantPort || ok != wantOK {
				t.Fatalf("PrimaryPort() = (%+v, %t), want (%+v, %t)", port, ok, wantPort, wantOK)
			}
		})
	}
}

func TestEmberSchemaSupport(t *testing.T) {
	for schema := 1; schema <= CurrentEmberSchema; schema++ {
		source, _ := emberReviewFixture(t)
		source.Schema = schema

		source.RequiredPorts = []RequiredPort{{Container: 25565, Protocol: NetworkTCP}}
		if err := source.Validate(); err != nil {
			t.Fatalf("supported schema %d rejected: %v", schema, err)
		}

		normalized := source.Normalized()
		if normalized.Schema != CurrentEmberSchema || normalized.RequiredPorts[0].Primary != (schema == 1) {
			t.Fatalf("schema %d did not normalize correctly: %+v", schema, normalized)
		}
	}

	for _, schema := range []int{0, -1, CurrentEmberSchema + 1} {
		source, _ := emberReviewFixture(t)

		source.Schema = schema
		if err := source.Validate(); err == nil {
			t.Fatal("unsupported version was not rejected by validation")
		}
	}
}
