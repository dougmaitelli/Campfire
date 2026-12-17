package service

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"
	"campfire/internal/shared/model"
)

func TestPluginModuleIntegrityAcrossApprovalExecutionAndRollback(t *testing.T) {
	ctx := t.Context()
	activity, db, _, _ := activityFixture(t)
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, activity.deployment)
	m := plugins.Manifest{ID: "example.notify", Schema: 1, APIVersion: 1, Name: "Notify", Version: "1.0.0", Permissions: []string{"events.power"}}

	first, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(state, "plugins", m.ID, first.Digest, "plugin.wasm")

	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	config := plugins.Config{Digest: first.Digest, ServerIDs: []string{"game"}}

	configured, err := s.Configure(ctx, m.ID, first.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	approval := plugins.Approval{Digest: first.Digest, Permissions: m.Permissions, ServerIDs: config.ServerIDs}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Enable(ctx, m.ID, configured.Revision, approval); !errors.Is(err, plugins.ErrModuleUnavailable) {
		t.Fatal("enabled a missing module", err)
	}

	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}

	enabled, err := s.Enable(ctx, m.ID, configured.Revision, approval)
	if err != nil {
		t.Fatal(err)
	}

	// Swap in a different, valid program after approval. A restart must not
	// adopt the file, even though its package directory still matches.
	other, err := parsePlugin(ctx, pluginBundle(t, m, 1))
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, other.Module, 0600); err != nil {
		t.Fatal(err)
	}

	s = NewPluginService(db.ORM(), state, activity.deployment)
	fact := events.OperationFinished{OperationID: "run", ServerID: "game", Action: model.ServerActionStart, State: execution.Succeeded}

	if _, err := repository.NewEventPublisher(db.ORM(), false).Publish(ctx, fact, time.Now()); err != nil {
		t.Fatal(err)
	}

	if claimed, err := s.deliverPlugin(ctx); err != nil || !claimed {
		t.Fatal("expected a delivery attempt", err)
	}

	history, err := s.Activity(ctx, m.ID, pagination.Request{Page: 1, Size: 10})
	if err != nil || len(history.Items) != 1 || history.Items[0].State != "failed" || history.Items[0].Error != "plugin.module_unavailable" {
		t.Fatal("worker did not reject changed code", history, err)
	}

	disabled, err := s.Disable(ctx, m.ID, enabled.Revision)
	if err != nil {
		t.Fatal(err)
	}

	m.Version = "2.0.0"

	second, err := s.Update(ctx, m.ID, disabled.Revision, pluginBundle(t, m, 1))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Rollback(ctx, m.ID, second.Revision); !errors.Is(err, plugins.ErrModuleUnavailable) {
		t.Fatal("accepted a modified rollback file", err)
	}

	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}

	rolled, err := s.Rollback(ctx, m.ID, second.Revision)
	if err != nil || rolled.Digest != first.Digest {
		t.Fatal("restoring the file did not recover rollback", rolled, err)
	}
}

func TestPluginModuleCleanupPreservesBothLiveVersions(t *testing.T) {
	ctx := t.Context()
	_, db, _, _ := activityFixture(t)
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, nil)
	m := plugins.Manifest{ID: "example.cleanup", Schema: 1, APIVersion: 1, Name: "Cleanup", Version: "1.0.0", Permissions: []string{"events.power"}}

	first, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	m.Version = "2.0.0"

	second, err := s.Update(ctx, m.ID, first.Revision, pluginBundle(t, m, 1))
	if err != nil {
		t.Fatal(err)
	}

	m.Version = "3.0.0"

	third, err := s.Update(ctx, m.ID, second.Revision, pluginBundle(t, m, 2))
	if err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(state, "plugins")
	old := filepath.Join(root, m.ID, first.Digest)

	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("superseded version retained", err)
	}

	// Simulate a crash after publication but before the database commit.
	m.Version = "4.0.0"

	orphan, err := parsePlugin(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	dir, err := s.modules.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()

	if _, err := s.modules.Publish(dir, orphan); err != nil {
		t.Fatal(err)
	}

	if err := s.Remove(ctx, m.ID, third.Revision); !errors.Is(err, plugins.ErrUnavailable) {
		t.Fatal("another writer raced uncommitted publication", err)
	}

	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}

	s = NewPluginService(db.ORM(), state, nil)
	s.Start(ctx)
	s.Close()

	if _, err := os.Stat(filepath.Join(root, m.ID, orphan.Digest)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("orphan survived startup", err)
	}

	rolled, err := s.Rollback(ctx, m.ID, third.Revision)
	if err != nil || rolled.Digest != second.Digest {
		t.Fatal("lost previous version", err)
	}

	restored, err := s.Rollback(ctx, m.ID, rolled.Revision)
	if err != nil || restored.Digest != third.Digest {
		t.Fatal("lost current version", err)
	}

	if err := s.Remove(ctx, m.ID, restored.Revision); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(root, m.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removal left current or rollback files", err)
	}
}
