//go:build !production

package devspark

import (
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/devfixture"
	"campfire/internal/shared/model"
)

func TestPreMarkerDeveloperPanelInventoryIsNotReseeded(t *testing.T) {
	ctx := t.Context()
	db, dir := legacyDB(t)

	// No simulator tables or seed markers remain, but the panel's custom
	// fleet must not be mistaken for a first boot.
	custom := database.Spark{ID: "custom-node", Name: "Edited node"}
	if err := db.ORM().Create(&custom).Error; err != nil {
		t.Fatal(err)
	}

	for range 2 {
		func() {
			r, err := Open(ctx, db.ORM(), Options{Directory: dir, DeveloperWorld: true})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()

			if err := r.SeedDeveloperWorld(ctx); err != nil {
				t.Fatal(err)
			}

			var nodes []database.Spark
			if err := db.ORM().Find(&nodes).Error; err != nil {
				t.Fatal(err)
			}

			if !r.PreservedInventory() || len(nodes) != 1 || nodes[0].ID != custom.ID || nodes[0].Name != custom.Name {
				t.Fatalf("pre-marker fleet changed: %+v", nodes)
			}
		}()
	}
}

func TestDeveloperUpgradeDoesNotRequireOriginalExamples(t *testing.T) {
	ctx := t.Context()

	db, dir := legacyDB(t)
	if err := db.ORM().AutoMigrate(&devfixture.SeedMarker{}, &runtimeRecord{}); err != nil {
		t.Fatal(err)
	}
	// The user has removed every bundled server/account. Keep an interrupted
	// custom installation; don't recreate examples to satisfy old fixture scripts.
	if err := db.ORM().Create(&devfixture.SeedMarker{ID: 1}).Error; err != nil {
		t.Fatal(err)
	}

	registerTestSparks(t, db.ORM(), "custom-node")

	rec := newRecord("custom-node", deployment("custom-node", "custom"))
	rec.State = model.RuntimeStateInstalling
	rec.Operation = model.ServerActionInstall
	rec.OperationID = "custom-operation"
	rec.OperationState = model.OperationRunning
	rec.ConsolePhase = model.LogInstallation
	rec.Logs = "[installer] unfinished\n"

	rec.Files = fileTree{"save": "partial"}
	if err := db.ORM().Create(&rec).Error; err != nil {
		t.Fatal(err)
	}

	for range 2 {
		r, err := Open(ctx, db.ORM(), Options{Directory: dir, DeveloperWorld: true})
		if err != nil {
			t.Fatal(err)
		}

		if err := r.SeedDeveloperWorld(ctx); err != nil {
			r.Close()
			t.Fatal(err)
		}

		if !r.PreservedInventory() {
			r.Close()
			t.Fatal("existing world mistaken for a fresh developer inventory")
		}

		var servers int64
		if err := db.ORM().Model(&database.Server{}).Count(&servers).Error; err != nil || servers != 0 {
			r.Close()
			t.Fatalf("bundled inventory returned: count=%d, err=%v", servers, err)
		}

		status := action(t, r, "custom-node", model.RuntimeRequest{ServerID: "custom", Action: model.ServerActionStatus})
		if status.Busy || status.State != model.RuntimeStateNotInstalled || status.OperationID != rec.OperationID || status.OperationState != model.OperationInterrupted {
			r.Close()
			t.Fatalf("interrupted operation lost: %+v", status)
		}

		if got := fileOn(t, r, "custom-node", model.FileOperationRead, model.FileRequest{ServerID: "custom", Path: "save"}); string(got.Data) != "partial" {
			t.Fatalf("partial installation lost: %q", got.Data)
		}

		r.Close()
	}
}
