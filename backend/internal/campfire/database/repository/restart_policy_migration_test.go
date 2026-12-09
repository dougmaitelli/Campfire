package repository_test

import (
	"campfire/internal/campfire/database"
	"campfire/internal/shared/model"
	"testing"
)

func TestSchema17PreservesExistingRestartBehavior(t *testing.T) {
	src := testDatabaseSource(t)

	db, err := database.Open(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range []any{&database.Spark{ID: "node", Name: "Node"}, &database.Ember{ID: "ember", Name: "Ember"}, &database.Server{ID: "old", Name: "Old", SparkID: "node", EmberID: "ember", Variables: map[string]string{}, Ports: []model.ServerPort{}}} {
		if err := db.ORM().Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, q := range []string{"ALTER TABLE servers DROP COLUMN restart_policy", "ALTER TABLE servers DROP COLUMN retained_reservation", "UPDATE schema_migrations SET version = 17"} {
		if err := db.ORM().Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = database.Open(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	var row database.Server
	if err := db.ORM().First(&row, "id = ?", "old").Error; err != nil || row.RestartPolicy != model.RestartUnlessStopped || row.RetainedReservation != nil {
		t.Fatal(row.RestartPolicy, err)
	}
}
