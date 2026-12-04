package repository_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/shared/model"
)

func TestServerDisplayMetadataTracksItsEmber(t *testing.T) {
	ctx := t.Context()
	db, _ := historyStore(t)
	embers := repository.NewEmberRepository(db.ORM())
	servers := repository.NewServerRepository(db.ORM())

	ember := model.Ember{Schema: 2, ID: "game", Name: "Game", ArtURL: "/original.svg", RequiredPorts: []model.RequiredPort{{Container: 2456, Protocol: model.NetworkUDP, Description: "Original label"}}}
	if err := embers.Create(ctx, ember); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Create(&database.Spark{ID: "node", Name: "Node"}).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Omit("Spark", "Ember", "Owner").Create(&database.Server{ID: "server", Name: "Server", EmberID: ember.ID, SparkID: "node", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}).Error; err != nil {
		t.Fatal(err)
	}

	check := func() {
		t.Helper()

		server, err := servers.Get(ctx, "server")
		if err != nil {
			t.Fatal(err)
		}

		label := ember.RequiredPorts[0].Description
		if server.PortDescriptions["2456/udp"] != label || server.EmberArtURL != ember.ArtURL {
			t.Fatalf("stale display metadata: %v, %q", server.PortDescriptions, server.EmberArtURL)
		}

		configuration, err := json.Marshal(server.ServerConfiguration)
		if err != nil || strings.Contains(string(configuration), label) || strings.Contains(string(configuration), ember.ArtURL) {
			t.Fatal("display metadata in server configuration", string(configuration), err)
		}
	}
	check()

	ember.ArtURL = "/replacement.svg"

	ember.RequiredPorts[0].Description = "New label"
	if err := embers.Replace(ctx, ember); err != nil {
		t.Fatal(err)
	}

	check()
}
