package service

import (
	"bytes"
	"errors"
	"fmt"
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

	"gorm.io/gorm"
)

func TestPluginRejectedInstallAtCapacityLeavesNoModule(t *testing.T) {
	ctx := t.Context()
	_, db, _, _ := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), nil)
	m := plugins.Manifest{ID: "example.extra", Schema: 1, APIVersion: 1, Name: "Extra", Version: "1.0.0", Permissions: []string{"events.power"}}
	item := plugins.Installation{Manifest: m, State: "installed", Generation: "first", Digest: "package", ModuleDigest: "module", Settings: map[string]string{}, Secrets: map[string]string{}}

	for i := range 32 {
		item.Manifest.ID = fmt.Sprintf("example.plugin%d", i)
		if err := s.store.Create(ctx, item); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := s.Install(ctx, pluginBundle(t, m, 0)); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("expected full catalog rejection", err)
	}

	if _, err := os.Stat(filepath.Join(s.modules.Directory, m.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected installation retained a package directory", err)
	}
}

func TestPluginDuplicateInstallPreservesSharedAndRepairedModules(t *testing.T) {
	ctx := t.Context()
	_, db, _, _ := activityFixture(t)
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, nil)
	m := plugins.Manifest{ID: "example.shared", Schema: 1, APIVersion: 1, Name: "Shared", Version: "1.0.0", Permissions: []string{"events.power"}}
	firstPackage := pluginBundle(t, m, 0)

	first, err := s.Install(ctx, firstPackage)
	if err != nil {
		t.Fatal(err)
	}

	m.Version = "2.0.0"
	secondPackage := pluginBundle(t, m, 1)

	second, err := s.Update(ctx, m.ID, first.Revision, secondPackage)
	if err != nil {
		t.Fatal(err)
	}

	reject := func(data []byte) {
		t.Helper()

		if _, err := s.Install(ctx, data); !errors.Is(err, plugins.ErrConflict) {
			t.Fatal("expected duplicate installation rejection", err)
		}
	}

	m.Version = "3.0.0"
	thirdPackage := pluginBundle(t, m, 2)

	reject(thirdPackage)

	versions := filepath.Join(s.modules.Directory, m.ID)
	if entries, err := os.ReadDir(versions); err != nil || len(entries) != 2 {
		t.Fatal("duplicate installation left an unreferenced version", entries, err)
	}

	_, otherDB, _, _ := activityFixture(t)
	other := NewPluginService(otherDB.ORM(), state, nil)

	third, err := other.Install(ctx, thirdPackage)
	if err != nil {
		t.Fatal(err)
	}

	reject(thirdPackage)

	if _, err := other.Enable(ctx, m.ID, third.Revision, plugins.Approval{Digest: third.Digest, Permissions: m.Permissions}); err != nil {
		t.Fatal("duplicate installation removed another catalog's module", err)
	}

	repair := func(digest string, data []byte) {
		t.Helper()

		if err := os.Remove(filepath.Join(versions, digest, "plugin.wasm")); err != nil {
			t.Fatal(err)
		}

		reject(data)
	}

	repair(first.Digest, firstPackage)
	repair(second.Digest, secondPackage)

	rolled, err := s.Rollback(ctx, m.ID, second.Revision)
	if err != nil || rolled.Digest != first.Digest {
		t.Fatal("rejected upload removed the repaired rollback module", err)
	}

	if restored, err := s.Rollback(ctx, m.ID, rolled.Revision); err != nil || restored.Digest != second.Digest {
		t.Fatal("rejected upload removed the repaired current module", err)
	}
}

func TestPluginRejectedUpdateRemovesOnlyNewModule(t *testing.T) {
	t.Run("conditional", func(t *testing.T) { rejectRacingPluginUpdate(t, true) })
	t.Run("unconditional", func(t *testing.T) { rejectRacingPluginUpdate(t, false) })
}

func rejectRacingPluginUpdate(t *testing.T, conditional bool) {
	t.Helper()

	ctx := t.Context()
	_, db, _, _ := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), nil)
	m := plugins.Manifest{ID: "example.stale", Schema: 1, APIVersion: 1, Name: "Stale", Version: "1.0.0", Permissions: []string{"events.power"}}

	first, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	// Advance the stored revision just after the initial review read. The
	// returned snapshot still matches, but the final compare-and-swap loses.
	changed := false

	if err := db.ORM().Callback().Query().After("gorm:query").Register("test:advance-plugin-revision", func(tx *gorm.DB) {
		if changed || tx.Statement.Table != "plugins" {
			return
		}

		changed = true
		_ = tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE plugins SET generation = ? WHERE id = ?", "newer", m.ID).Error)
	}); err != nil {
		t.Fatal(err)
	}

	m.Version = "2.0.0"

	var revision string
	if conditional {
		revision = first.Revision
	}

	if _, err := s.Update(ctx, m.ID, revision, pluginBundle(t, m, 1)); !errors.Is(err, plugins.ErrRevision) {
		t.Fatal("expected a stale update rejection", err)
	}

	versions, err := os.ReadDir(filepath.Join(s.modules.Directory, m.ID))
	if err != nil || len(versions) != 1 || versions[0].Name() != first.Digest {
		t.Fatal("stale update retained a new version or removed the original", versions, err)
	}
}

func TestPluginUnconfirmedCommitKeepsPublishedModule(t *testing.T) {
	ctx := t.Context()
	_, db, _, _ := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), nil)
	m := plugins.Manifest{ID: "example.uncertain", Schema: 1, APIVersion: 1, Name: "Uncertain", Version: "1.0.0", Permissions: []string{"events.power"}}

	first, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	// A deferred foreign key fails at COMMIT, not during the catalog write.
	// Even without a visible reference, a commit error must not trigger unlink.
	if err := db.ORM().Exec(`
		CREATE TABLE missing_reference (id TEXT REFERENCES plugins(id) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER fail_install AFTER INSERT ON plugins BEGIN INSERT INTO missing_reference VALUES ('missing'); END;
		CREATE TRIGGER fail_update AFTER UPDATE ON plugins BEGIN INSERT INTO missing_reference VALUES ('missing'); END;
	`).Error; err != nil {
		t.Fatal(err)
	}

	check := func(data []byte, commitErr error) {
		t.Helper()

		if !errors.Is(commitErr, plugins.ErrUnavailable) {
			t.Fatal("unconfirmed commit was not reported as unavailable", commitErr)
		}

		p, err := parsePlugin(ctx, data)
		if err != nil {
			t.Fatal(err)
		}

		got, err := os.ReadFile(filepath.Join(s.modules.Directory, p.Manifest.ID, p.Digest, "plugin.wasm"))
		if err != nil || !bytes.Equal(got, p.Module) {
			t.Fatal("unconfirmed commit lost its published module", err)
		}
	}

	m.Version = "2.0.0"
	update := pluginBundle(t, m, 1)
	_, err = s.Update(ctx, m.ID, first.Revision, update)

	check(update, err)

	m.ID = "example.another"
	install := pluginBundle(t, m, 0)
	_, err = s.Install(ctx, install)

	check(install, err)
}

func TestPluginModuleIntegrityAcrossApprovalExecutionAndRollback(t *testing.T) {
	ctx := t.Context()
	activity, db, _, _ := activityFixture(t)
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, activity.lifecycle)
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

	config := plugins.Config{ServerIDs: []string{"game"}}

	configured, err := s.Configure(ctx, m.ID, first.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	approval := plugins.Approval{Digest: first.Digest, Permissions: m.Permissions}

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

	s = NewPluginService(db.ORM(), state, activity.lifecycle)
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

func TestPluginModulesSurviveDatabaseSwitch(t *testing.T) {
	ctx := t.Context()
	state := t.TempDir()
	_, db, _, _ := activityFixture(t)
	original := NewPluginService(db.ORM(), state, nil)
	m := plugins.Manifest{ID: "example.original", Schema: 1, APIVersion: 1, Name: "Original", Version: "1.0.0", Permissions: []string{"events.power"}}

	first, err := original.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	m.Version = "2.0.0"

	second, err := original.Update(ctx, m.ID, first.Revision, pluginBundle(t, m, 1))
	if err != nil {
		t.Fatal(err)
	}

	_, empty, _, _ := activityFixture(t)
	other := NewPluginService(empty.ORM(), state, nil)
	other.Start(ctx)
	other.Close()

	m.ID = "example.other"

	installed, err := other.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	m.Version = "3.0.0"

	updated, err := other.Update(ctx, m.ID, installed.Revision, pluginBundle(t, m, 1))
	if err != nil {
		t.Fatal(err)
	}

	if err := other.Remove(ctx, m.ID, updated.Revision); err != nil {
		t.Fatal(err)
	}

	rolled, err := original.Rollback(ctx, first.Manifest.ID, second.Revision)
	if err != nil || rolled.Digest != first.Digest {
		t.Fatal("database switch lost the rollback version", err)
	}

	if restored, err := original.Rollback(ctx, first.Manifest.ID, rolled.Revision); err != nil || restored.Digest != second.Digest {
		t.Fatal("database switch lost the current version", err)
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

	pkg := pluginBundle(t, m, 2)

	third, err := s.Update(ctx, m.ID, second.Revision, pkg)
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

	if _, _, err := s.modules.Publish(dir, orphan); err != nil {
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

	rolled, err := s.Rollback(ctx, m.ID, third.Revision)
	if err != nil || rolled.Digest != second.Digest {
		t.Fatal("lost previous version", err)
	}

	restored, err := s.Update(ctx, m.ID, rolled.Revision, pkg)
	if err != nil || restored.Digest != third.Digest {
		t.Fatal("could not reinstall retained version", err)
	}

	if _, err := os.Stat(filepath.Join(root, m.ID, third.Digest, "plugin.wasm")); err != nil {
		t.Fatal("update deleted the reactivated version", err)
	}

	if _, err := os.Stat(filepath.Join(root, m.ID, orphan.Digest, "plugin.wasm")); err != nil {
		t.Fatal("startup or update deleted an unrelated version", err)
	}

	if err := s.Remove(ctx, m.ID, restored.Revision); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(root, m.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removal left managed versions behind", err)
	}
}
