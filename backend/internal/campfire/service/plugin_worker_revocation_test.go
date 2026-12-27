package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"

	"gorm.io/gorm"
)

func queuePluginStorageWrite(t *testing.T) (*PluginService, *database.Database, string) {
	t.Helper()

	ctx := t.Context()
	activity, db, _, _ := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), activity.lifecycle)
	m := plugins.Manifest{
		ID: "example.write", Schema: 1, APIVersion: 1, Name: "Write", Version: "1.0.0",
		UpdateURL:   "https://releases.example.org/write.campfire-plugin",
		Permissions: []string{plugins.PermissionStorage},
		Actions:     []plugins.Action{{ID: "save", Name: "Save", Triggers: []plugins.ActionMode{plugins.ActionManual}}},
	}

	// handle() returns the result of campfire.put("x", "y").
	module := []byte("\x00asm\x01\x00\x00\x00" +
		"\x01\x0d\x02\x60\x00\x01\x7f\x60\x04\x7f\x7f\x7f\x7f\x01\x7f" +
		"\x02\x10\x01\x08campfire\x03put\x00\x01" +
		"\x03\x02\x01\x00\x05\x03\x01\x00\x01\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x01" +
		"\x0a\x0e\x01\x0c\x00\x41\x00\x41\x01\x41\x01\x41\x01\x10\x00\x0b" +
		"\x0b\x08\x01\x00\x41\x00\x0b\x02xy")

	installed, err := s.publishModule(ctx, plugins.Package{Manifest: m, Digest: fmt.Sprintf("%x", sha256.Sum256(module)), Module: module}, nil)
	if err != nil {
		t.Fatal(err)
	}

	configured, err := s.Configure(ctx, m.ID, installed.Revision, plugins.Config{Digest: installed.Digest, ServerIDs: []string{"game"}})
	if err != nil {
		t.Fatal(err)
	}

	enabled, err := s.Enable(ctx, m.ID, configured.Revision, plugins.Approval{Digest: installed.Digest, Permissions: m.Permissions})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.store.RunAction(ctx, m.ID, enabled.Revision, "game", "save", 1); err != nil {
		t.Fatal(err)
	}

	return s, db, m.ID
}

func TestPluginWorkerConsentSaveKeepsLease(t *testing.T) {
	ctx := t.Context()
	s, _, id := queuePluginStorageWrite(t)
	t.Cleanup(s.Close)

	work, _, err := s.store.Claim(ctx)
	if err != nil || work == nil {
		t.Fatal("expected a live lease", err)
	}

	item, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	config := plugins.Config{Digest: item.Digest, Settings: item.Settings, ServerIDs: item.ServerIDs, Automatic: new(true)}

	saved, err := s.Configure(ctx, id, item.Revision, config)
	if err != nil || saved.Revision != item.Revision {
		t.Fatal("consent changed the running configuration", saved, err)
	}

	if _, err := s.store.Invocation(ctx, *work); err != nil {
		t.Fatal("consent revoked a live invocation", err)
	}

	config.ServerIDs = nil
	config.Automatic = new(false)

	if _, err := s.Configure(ctx, id, saved.Revision, config); err != nil {
		t.Fatal(err)
	}

	if _, err := s.store.Invocation(ctx, *work); err == nil {
		t.Fatal("removing a grant with consent left a live invocation")
	}
}

func TestPluginWorkerLostStorageAcknowledgementBlocksReplay(t *testing.T) {
	ctx := t.Context()
	s, db, id := queuePluginStorageWrite(t)

	work, _, err := s.store.Claim(ctx)
	if err != nil || work == nil {
		t.Fatal("expected storage write", err)
	}

	pool, err := db.ORM().DB()
	if err != nil {
		t.Fatal(err)
	}

	conn := db.ORM().Session(&gorm.Session{Initialized: true})
	conn.Statement.ConnPool = lostPluginAckPool{pool}
	s.store = repository.NewPluginRepository(conn)

	if err := s.invoke(ctx, *work, &repository.PluginResult{}); !errors.Is(err, pluginruntime.ErrUnsafeRetry) {
		t.Fatal("lost acknowledgement did not prevent replay", err)
	}

	var value database.PluginValue
	if err := db.ORM().Where("plugin_id = ? AND key = ?", id, "x").Take(&value).Error; err != nil || string(value.Value) != "y" {
		t.Fatal("expected committed storage write", value, err)
	}
}

func TestPluginWorkerCancelsActionOnActorDemotion(t *testing.T) {
	ctx := t.Context()
	s, db, id := queuePluginStorageWrite(t)

	if err := db.ORM().Model(&database.Plugin{}).Where("id = ?", id).Update("failures", 4).Error; err != nil {
		t.Fatal(err)
	}

	// Demote the actor once Invocation has loaded the authorized installation,
	// leaving the lease live but withdrawing authority for the guest's write.
	demoted := false

	if err := db.ORM().Callback().Query().After("gorm:query").Register("test:demote-plugin-actor", func(tx *gorm.DB) {
		item, ok := tx.Statement.Dest.(*database.Plugin)
		if !ok || demoted || item.ID != id {
			return
		}

		demoted = true
		_ = tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Model(&database.User{}).Where("id = ?", 1).Update("role_id", database.UserRole).Error)
	}); err != nil {
		t.Fatal(err)
	}

	if claimed, err := s.deliverPlugin(ctx); err != nil || !claimed || !demoted {
		t.Fatal("expected live invocation with demotion", claimed, demoted, err)
	}

	history, err := s.Activity(ctx, id, pagination.Request{Page: 1, Size: 10})
	if err != nil || len(history.Items) != 1 || history.Items[0].State != plugins.RunCancelled || history.Items[0].Error != "" {
		t.Fatal("revoked action not cancelled", history, err)
	}

	item, err := s.Get(ctx, id)
	if err != nil || item.State != plugins.Enabled || item.Failures != 4 {
		t.Fatal("revocation changed plugin health", item, err)
	}
}
