package service

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/events"
	"campfire/internal/campfire/execution"
	"campfire/internal/campfire/pagination"
	"campfire/internal/campfire/plugins"
	"campfire/internal/campfire/secretstore"
	"campfire/internal/shared/model"

	"gorm.io/gorm"
)

func pluginBundle(t *testing.T, m plugins.Manifest, result byte) []byte {
	t.Helper()

	// Export one page of memory and handle() returning the chosen outcome.
	module := []byte("\x00asm\x01\x00\x00\x00\x01\x05\x01\x60\x00\x01\x7f\x03\x02\x01\x00\x05\x03\x01\x00\x01\x07\x13\x02\x06memory\x02\x00\x06handle\x00\x00\x0a\x06\x01\x04\x00\x41\x00\x0b")
	module[len(module)-2] = result

	return pluginModuleBundle(t, m, module)
}

func pluginModuleBundle(t *testing.T, m plugins.Manifest, module []byte) []byte {
	t.Helper()

	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer

	z := zip.NewWriter(&buf)
	for _, entry := range []struct {
		name    string
		content []byte
	}{{"manifest.json", manifest}, {"plugin.wasm", module}} {
		w, err := z.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := w.Write(entry.content); err != nil {
			t.Fatal(err)
		}
	}

	if err := z.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func TestPluginReplacementRequiresNewApprovalAndRetiresIncompatibleSecrets(t *testing.T) {
	ctx := t.Context()
	activity, db, _, _ := activityFixture(t)
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, activity.lifecycle)
	m := plugins.Manifest{ID: "example.events", Schema: 1, APIVersion: 1, Name: "Events", Version: "1.0.0", Permissions: []string{"events.power"}, Settings: []plugins.Setting{{Key: "token", Type: "secret", Required: true}, {Key: "chat", Type: "integer"}}}

	first, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	config := plugins.Config{Digest: first.Digest, ServerIDs: []string{"game"}, Settings: plugins.Settings{"token": "never-public", "chat": "-10"}}
	if _, err := s.Configure(ctx, m.ID, first.Revision, config); !errors.Is(err, plugins.ErrInvalid) {
		t.Fatal("invalid setting was accepted", err)
	}

	config.Settings["chat"] = int64(-10)

	configured, err := s.Configure(ctx, m.ID, first.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	item, err := s.store.Get(ctx, m.ID)
	if err != nil || item.Secrets["token"] == "" || item.Settings["token"] != "" {
		t.Fatal("credential not protected", err)
	}

	ref := item.Secrets["token"]

	delete(config.Settings, "token")

	saved, err := s.Configure(ctx, m.ID, configured.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	m.Version = "1.1.0"
	m.Permissions = append(m.Permissions, "http")
	m.Network.Hosts = []string{"example.org"}

	pkg := pluginBundle(t, m, 1)
	if _, err := s.Update(ctx, m.ID, configured.Revision, pkg); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("stale package review replaced a changed installation", err)
	}

	updated, err := s.Update(ctx, m.ID, saved.Revision, pkg)
	if err != nil || updated.State != "disabled" || updated.Settings["chat"] != int64(-10) || !slices.Equal(updated.ConfiguredSecrets, []string{"token"}) {
		t.Fatal("compatible settings not retained", updated, err)
	}

	approval := plugins.Approval{Digest: updated.Digest, Permissions: first.Manifest.Permissions}
	if _, err := s.Enable(ctx, m.ID, updated.Revision, approval); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("older grants enabled expanded access", err)
	}

	rolled, err := s.Rollback(ctx, m.ID, updated.Revision)
	if err != nil || rolled.Digest != first.Digest || rolled.State != "disabled" || rolled.PreviousManifest == nil || !slices.Equal(rolled.PreviousManifest.Network.Hosts, m.Network.Hosts) {
		t.Fatal("incorrect rollback", rolled, err)
	}

	if _, err := s.Rollback(ctx, m.ID, updated.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("stale confirmation swapped the packages back", err)
	}

	approval.Digest = first.Digest

	enabled, err := s.Enable(ctx, m.ID, rolled.Revision, approval)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Disable(ctx, m.ID, rolled.Revision); !errors.Is(err, plugins.ErrConflict) {
		t.Fatal("stale disable stopped a newly enabled plugin", err)
	}

	disabled, err := s.Disable(ctx, m.ID, enabled.Revision)
	if err != nil {
		t.Fatal(err)
	}

	m.Settings[0].Type = "string"

	updated, err = s.Update(ctx, m.ID, disabled.Revision, pluginBundle(t, m, 0))
	if err != nil || len(updated.ConfiguredSecrets) != 0 || updated.Settings["token"] != nil {
		t.Fatal("secret was reclassified as public", err)
	}

	reloaded, err := s.Get(ctx, m.ID)
	if err != nil || reloaded.PreviousManifest == nil || updated.PreviousManifest == nil || !slices.Equal(reloaded.PreviousManifest.Settings, first.Manifest.Settings) || !slices.Equal(updated.PreviousManifest.Settings, reloaded.PreviousManifest.Settings) {
		t.Fatal("missing rollback setting definitions", reloaded, err)
	}

	if _, err := s.secrets.Get(ref); !errors.Is(err, secretstore.ErrUnavailable) {
		t.Fatal("obsolete credential is still readable", err)
	}
}

// Commit the real transaction but lose the acknowledgement on its way back.
type lostPluginAckPool struct{ *sql.DB }
type lostPluginAckTx struct {
	*sql.Tx
	updated bool
}

func (p lostPluginAckPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}

	return &lostPluginAckTx{Tx: tx}, nil
}

// Only lose the installation update, not the preceding read or cleanup intent.
func (tx *lostPluginAckTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if strings.HasPrefix(query, "UPDATE ") {
		tx.updated = true
	}

	return tx.Tx.ExecContext(ctx, query, args...)
}

func (tx *lostPluginAckTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}

	if tx.updated {
		return errors.New("lost commit acknowledgement")
	}

	return nil
}

func TestPluginSecretCleanupRequiresKnownRollback(t *testing.T) {
	activity, db, _, _ := activityFixture(t)
	ctx := t.Context()
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, activity.lifecycle)
	m := plugins.Manifest{ID: "example.credentials", Schema: 1, APIVersion: 1, Name: "Credentials", Version: "1.0.0", Permissions: []string{"events.power"}, Settings: []plugins.Setting{{Key: "token", Type: "secret", Required: true}}}

	p, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	config := plugins.Config{Digest: p.Digest, ServerIDs: []string{"missing"}, Settings: plugins.Settings{"token": "rejected"}}
	if _, err := s.Configure(ctx, m.ID, p.Revision, config); !errors.Is(err, plugins.ErrScope) {
		t.Fatal("invalid server scope accepted", err)
	}

	if refs, err := filepath.Glob(filepath.Join(s.secrets.Directory, "secret-*")); err != nil || len(refs) != 0 {
		t.Fatal("rolled-back credential retained", err)
	}

	pool, err := db.ORM().DB()
	if err != nil {
		t.Fatal(err)
	}

	conn := db.ORM().Session(&gorm.Session{Initialized: true})
	conn.Statement.ConnPool = lostPluginAckPool{pool}

	interrupted := NewPluginService(conn, state, activity.lifecycle)

	config.ServerIDs = []string{"game"}
	config.Settings["token"] = "original"

	p, err = s.Configure(ctx, m.ID, p.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	before, err := s.store.Get(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}

	config.Settings["token"] = "committed"

	if _, err := interrupted.Configure(ctx, m.ID, p.Revision, config); !errors.Is(err, plugins.ErrUnavailable) {
		t.Fatal("ambiguous save did not report failure", err)
	}

	current, err := s.store.Get(ctx, m.ID)
	if err != nil || current.Generation == p.Revision {
		t.Fatal("expected a committed configuration", err)
	}

	if value, err := s.secrets.Get(current.Secrets["token"]); err != nil || value != config.Settings["token"] {
		t.Fatal("lost acknowledgement destroyed the committed credential", err)
	}

	if _, err := s.secrets.Get(before.Secrets["token"]); !errors.Is(err, secretstore.ErrUnavailable) {
		t.Fatal("lost acknowledgement left a retired credential", err)
	}

	m.Version = "2.0.0"
	if _, err := interrupted.Update(ctx, m.ID, current.Generation, pluginBundle(t, m, 1)); !errors.Is(err, plugins.ErrUnavailable) {
		t.Fatal("ambiguous update did not report failure", err)
	}

	updated, err := s.Get(ctx, m.ID)
	if err != nil || updated.Manifest.Version != m.Version {
		t.Fatal("expected a committed replacement", err)
	}

	approval := plugins.Approval{Digest: updated.Digest, Permissions: m.Permissions}
	if _, err := s.Enable(ctx, m.ID, updated.Revision, approval); err != nil {
		t.Fatal("lost acknowledgement destroyed the committed module", err)
	}
}

func TestPluginCredentialRecoveryAcrossRestart(t *testing.T) {
	ctx := t.Context()
	_, db, _, _ := activityFixture(t)
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, nil)
	m := plugins.Manifest{ID: "example.cleanup", Schema: 1, APIVersion: 1, Name: "Cleanup", Version: "1.0.0", Permissions: []string{"events.power"}, Settings: []plugins.Setting{{Key: "token", Type: "secret"}}}

	p, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	// An unrelated file in the same store isn't owned by this catalog.
	other, err := s.secrets.Put("unrelated")
	if err != nil {
		t.Fatal(err)
	}

	config := plugins.Config{Digest: p.Digest, Settings: plugins.Settings{"token": "initial"}}
	if _, err := s.Configure(ctx, m.ID, p.Revision, config); err != nil {
		t.Fatal(err)
	}

	item, err := s.store.Get(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate interruption before one save and after another commit, before
	// either deferred cleanup runs. Startup may not race an active publisher.
	dir, err := s.modules.Lock()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = dir.Close() })

	write := func(value string) string {
		t.Helper()

		ref, err := s.secrets.PutTracked(value, func(ref string) error { return s.store.TrackSecret(ctx, ref) })
		if err != nil {
			t.Fatal(err)
		}

		return ref
	}

	uncommitted := write("uncommitted")
	retired := item.Secrets["token"]
	item.Secrets["token"] = write("current")

	peer := NewPluginService(db.ORM(), state, nil)
	peer.Start(ctx)
	peer.Close()

	if _, err := s.secrets.Get(item.Secrets["token"]); err != nil {
		t.Fatal("cleanup removed a credential during publication", err)
	}

	current, err := s.save(ctx, item)
	if err != nil {
		t.Fatal(err)
	}

	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := NewPluginService(db.ORM(), state, nil)
	reopened.Start(ctx)
	reopened.Close()

	for _, ref := range []string{uncommitted, retired} {
		if _, err := reopened.secrets.Get(ref); !errors.Is(err, secretstore.ErrUnavailable) {
			t.Fatal("orphaned credential survived restart", err)
		}
	}

	if value, err := reopened.secrets.Get(item.Secrets["token"]); err != nil || value != "current" {
		t.Fatal("lost committed credential on restart", err)
	}

	if err := reopened.Remove(ctx, m.ID, current.Revision); err != nil {
		t.Fatal(err)
	}

	if _, err := reopened.secrets.Get(item.Secrets["token"]); !errors.Is(err, secretstore.ErrUnavailable) {
		t.Fatal("credential survived removal", err)
	}

	if value, err := reopened.secrets.Get(other); err != nil || value != "unrelated" {
		t.Fatal("deleted unrelated credential", err)
	}

	if refs, err := reopened.store.PendingSecrets(ctx); err != nil || len(refs) != 0 {
		t.Fatal("cleanup was not acknowledged", err)
	}
}

func TestPluginTypedSettingsPreserveGuestInput(t *testing.T) {
	ctx := t.Context()
	activity, db, _, _ := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), activity.lifecycle)
	t.Cleanup(s.Close)

	m := plugins.Manifest{
		ID: "example.typed", Schema: 1, APIVersion: 1, Name: "Typed", Version: "1.0.0",
		Permissions: []string{"events.power"}, UpdateURL: "https://example.org/latest",
		Settings: []plugins.Setting{{Key: "limit", Type: "integer", Required: true}, {Key: "active", Type: "boolean", Required: true}},
	}

	view, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	item, err := s.store.Get(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}

	// An existing installation may have a signed, zero-padded integer.
	item.Settings = map[string]string{"limit": "+007", "active": "false"}

	saved, err := s.save(ctx, item)
	if err != nil || saved.Settings["limit"] != int64(7) || saved.Settings["active"] != false {
		t.Fatal("could not read the stored settings", saved.Settings, err)
	}

	config := plugins.Config{Digest: view.Digest, Settings: saved.Settings, Automatic: new(true)}

	updated, err := s.Configure(ctx, m.ID, saved.Revision, config)
	if err != nil || updated.Revision != saved.Revision {
		t.Fatal("resubmitting existing settings interrupted the plugin", err)
	}

	config.Settings["limit"] = int64(0)

	updated, err = s.Configure(ctx, m.ID, updated.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Enable(ctx, m.ID, updated.Revision, plugins.Approval{Digest: view.Digest, Permissions: m.Permissions}); err != nil {
		t.Fatal("false and zero must satisfy required settings", err)
	}

	item, err = s.store.Get(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}

	values, err := s.values(item)
	if err != nil || values["limit"] != "0" || values["active"] != "false" {
		t.Fatal("guest read interface lost zero or false", values, err)
	}
}

func TestPluginLiveConfigurationRequiresCompleteSettingsAndFreshRevision(t *testing.T) {
	ctx := t.Context()
	activity, db, _, _ := activityFixture(t)
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, activity.lifecycle)
	m := plugins.Manifest{
		ID: "example.live", Schema: 1, APIVersion: 1, Name: "Live", Version: "1.0.0", Permissions: []string{"events.power"},
		Settings: []plugins.Setting{{Key: "token", Type: "secret", Required: true}, {Key: "channel", Type: "string", Required: true}},
	}

	installed, err := s.Install(ctx, pluginBundle(t, m, 0))
	if err != nil {
		t.Fatal(err)
	}

	config := plugins.Config{Digest: installed.Digest, Settings: plugins.Settings{"token": "original", "channel": "old"}}

	configured, err := s.Configure(ctx, m.ID, installed.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	enabled, err := s.Enable(ctx, m.ID, configured.Revision, plugins.Approval{Digest: installed.Digest, Permissions: m.Permissions})
	if err != nil || enabled.State != "enabled" || len(enabled.ServerIDs) != 0 {
		t.Fatal("package approval required a server", enabled, err)
	}

	config.ServerIDs = []string{"game"}
	config.Settings = plugins.Settings{"channel": "new"}

	assigned, err := s.Configure(ctx, m.ID, enabled.Revision, config)
	if err != nil || assigned.State != "enabled" || !slices.Equal(assigned.ConfiguredSecrets, []string{"token"}) {
		t.Fatal("assignment lost authorization or saved secret", assigned, err)
	}

	for _, settings := range []plugins.Settings{{"token": "", "channel": "new"}, {"token": "replacement"}} {
		config.Settings = settings
		if _, err := s.Configure(ctx, m.ID, assigned.Revision, config); !errors.Is(err, plugins.ErrInvalid) {
			t.Fatal("live edit cleared a required setting", err)
		}
	}

	config.Settings = plugins.Settings{"token": "rotated", "channel": "latest"}
	if _, err := s.Configure(ctx, m.ID, enabled.Revision, config); !errors.Is(err, plugins.ErrRevision) {
		t.Fatal("stale configuration changed a live plugin", err)
	}

	old, err := s.store.Get(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}

	changed, err := s.Configure(ctx, m.ID, assigned.Revision, config)
	if err != nil || changed.State != "enabled" || changed.Revision == assigned.Revision || changed.Settings["token"] != nil {
		t.Fatal("rotation changed approval or exposed a secret", changed, err)
	}

	if _, err := s.secrets.Get(old.Secrets["token"]); !errors.Is(err, secretstore.ErrUnavailable) {
		t.Fatal("retired credential still available", err)
	}

	reopened := NewPluginService(db.ORM(), state, activity.lifecycle)

	current, err := reopened.store.Get(ctx, m.ID)
	if err != nil || current.State != "enabled" || !slices.Equal(current.ServerIDs, config.ServerIDs) {
		t.Fatal("live configuration did not persist", current, err)
	}

	if values, err := reopened.values(current); err != nil || values["token"] != "rotated" || values["channel"] != "latest" {
		t.Fatal("new invocation did not receive the saved configuration", err)
	}
}

func TestPluginStaleRemovalCannotDeleteReinstallation(t *testing.T) {
	ctx := t.Context()
	activity, db, _, _ := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), activity.lifecycle)
	m := plugins.Manifest{ID: "example.notify", Schema: 1, APIVersion: 1, Name: "Notify", Version: "1.0.0", Permissions: []string{"events.power"}}
	pkg := pluginBundle(t, m, 0)

	old, err := s.Install(ctx, pkg)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Remove(ctx, m.ID, old.Revision); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(s.modules.Directory, m.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removed plugin still has installed modules", err)
	}

	current, err := s.Install(ctx, pkg)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Remove(ctx, m.ID, old.Revision); !errors.Is(err, plugins.ErrRevision) {
		t.Fatal("deleted a new installation of the same package", err)
	}

	if got, err := s.Get(ctx, m.ID); err != nil || got.Revision != current.Revision {
		t.Fatal("replacement installation lost", got, err)
	}
}

func TestPluginWorkerSuspendsFailuresAndNotifiesOnlyAdministrators(t *testing.T) {
	ctx := t.Context()
	activity, db, _, _ := activityFixture(t)
	state := t.TempDir()
	s := NewPluginService(db.ORM(), state, activity.lifecycle)
	m := plugins.Manifest{ID: "example.broken", Schema: 1, APIVersion: 1, Name: "Broken", Version: "1.0.0", Permissions: []string{"events.power", "servers.read"}}

	p, err := s.Install(ctx, pluginBundle(t, m, 1))
	if err != nil {
		t.Fatal(err)
	}

	config := plugins.Config{Digest: p.Digest, ServerIDs: []string{"game"}}

	configured, err := s.Configure(ctx, m.ID, p.Revision, config)
	if err != nil {
		t.Fatal(err)
	}

	approval := plugins.Approval{Digest: p.Digest, Permissions: m.Permissions}
	if _, err := s.Enable(ctx, m.ID, configured.Revision, approval); err != nil {
		t.Fatal(err)
	}

	publisher := repository.NewEventPublisher(db.ORM(), false)

	for i := range 6 {
		e := events.OperationFinished{OperationID: fmt.Sprintf("run-%d", i), ServerID: "game", Action: model.ServerActionStart, State: execution.Succeeded}
		if _, err := publisher.Publish(ctx, e, time.Now()); err != nil {
			t.Fatal(err)
		}
	}

	// A new worker must pick up committed work without an in-memory wakeup.
	s = NewPluginService(db.ORM(), state, activity.lifecycle)
	for range 5 {
		if claimed, err := s.deliverPlugin(ctx); !claimed || err != nil {
			t.Fatal("lost work", err)
		}
	}

	if claimed, err := s.deliverPlugin(ctx); claimed || err != nil {
		t.Fatal("executed after suspension", err)
	}

	item, err := s.Get(ctx, m.ID)
	if err != nil || item.State != "faulted" || item.Failures != 5 {
		t.Fatal("repeated failures did not suspend", item, err)
	}

	inbox := repository.NewNotificationRepository(db.ORM())
	for _, user := range []int64{1, 2} {
		messages, err := inbox.Page(ctx, repository.NotificationAccess{UserID: user, Admin: user == 1}, false, pagination.Request{Page: 1, Size: pagination.DefaultSize})
		if err != nil || user == 1 && (len(messages.Items) != 1 || messages.Items[0].Message.Name != m.ID) || user == 2 && len(messages.Items) != 0 {
			t.Fatal("incorrect fault notification recipients", user, messages, err)
		}
	}

	history, err := s.Activity(ctx, m.ID, pagination.Request{Page: 1, Size: 10})
	if err != nil || len(history.Items) != 6 || history.Items[0].State != "cancelled" || history.Items[1].State != "failed" {
		t.Fatal("unexpected history", history, err)
	}

	if _, err := s.Enable(ctx, m.ID, item.Revision, approval); err != nil {
		t.Fatal(err)
	}

	if err := s.Retry(ctx, m.ID, history.Items[1].ID, history.Items[1].Revision); err != nil {
		t.Fatal(err)
	}

	if claimed, err := s.deliverPlugin(ctx); !claimed || err != nil {
		t.Fatal("manual recovery did not resume delivery", err)
	}
}
