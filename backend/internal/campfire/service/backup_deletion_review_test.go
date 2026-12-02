package service

import (
	"errors"
	"testing"

	"campfire/internal/shared/model"
)

func TestDeletionNeedsNeitherAnEmberReviewNorAnInitialDeployment(t *testing.T) {
	f, _, _, _ := backupFixture(t)
	d := f.service.Deployment
	input := f.server.ServerConfiguration
	input.Name, input.SparkID, input.Ports = "Never deployed", "target", nil

	server, err := d.Servers.CreateOwned(t.Context(), input, 1)
	if err != nil {
		t.Fatal(err)
	}

	ember, err := d.Embers.Get(t.Context(), server.EmberID)
	if err != nil {
		t.Fatal(err)
	}

	ember.Variables = append(ember.Variables, model.Variable{Name: "NEW_OPTIONAL_VALUE", Editable: true})
	if _, err := d.Embers.Replace(t.Context(), ember.ID, ember); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{server.ID, f.server.ID} {
		if err := d.Delete(t.Context(), id); err != nil {
			t.Fatal("deletion unnecessarily required configuration", err)
		}

		if _, err := d.Servers.Get(t.Context(), id); !errors.Is(err, ErrServerNotFound) {
			t.Fatal("server reservation remains", err)
		}
	}
}
