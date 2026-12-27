package service

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"campfire/internal/campfire/plugins"
)

func updateFixture(t *testing.T) (*PluginService, plugins.View, []byte) {
	t.Helper()

	_, db, _, _ := activityFixture(t)
	s := NewPluginService(db.ORM(), t.TempDir(), nil)
	t.Cleanup(s.Close)

	m := plugins.Manifest{
		Schema: 1, APIVersion: 1, ID: "example.updates", Name: "Updates", Version: "1.9.0",
		Permissions: []string{"events.power"}, UpdateURL: "https://releases.example.org/plugin.campfire-plugin",
	}
	data := pluginBundle(t, m, 0)

	view, err := s.Install(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}

	return s, view, data
}

func TestPluginUpdateDailyConsentAndReview(t *testing.T) {
	s, view, current := updateFixture(t)
	ctx := t.Context()
	m := view.Manifest
	m.Version = "1.10.0"
	m.Permissions = []string{"events.power", "storage"}
	candidate := pluginBundle(t, m, 0)
	remote := candidate
	now := time.Now()
	calls := 0
	updates := s.Updates.WithFetcher(func(_ context.Context, address string) ([]byte, error) {
		if address != view.Manifest.UpdateURL {
			t.Fatal("unexpected publisher", address)
		}

		calls++

		if remote == nil {
			return nil, errors.New("sensitive publisher details")
		}

		return remote, nil
	})
	updates.now = func() time.Time { return now }

	if err := updates.Sweep(ctx); err != nil || calls != 0 {
		t.Fatal("package declaration granted publisher access", err, calls)
	}

	if _, err := s.Configure(ctx, m.ID, view.Revision, plugins.Config{Digest: view.Digest, Automatic: new(true)}); err != nil {
		t.Fatal(err)
	}

	if err := updates.Sweep(ctx); err != nil || calls != 1 {
		t.Fatal("first automatic check", err, calls)
	}

	list, err := updates.List(ctx)
	if err != nil || len(list) != 1 || !list[0].Available || list[0].Version != m.Version || list[0].Digest == "" || list[0].CheckedAt != now.Unix() {
		t.Fatal("missing newer numeric version", list, err)
	}

	digest := list[0].Digest

	if _, err := updates.Download(ctx, m.ID, view.Revision, "stale"); !errors.Is(err, plugins.ErrConflict) || calls != 1 {
		t.Fatal("stale review contacted publisher", err, calls)
	}

	now = now.Add(23 * time.Hour)

	if err := updates.Sweep(ctx); err != nil || calls != 1 {
		t.Fatal("checked before due", err, calls)
	}

	data, err := updates.Download(ctx, m.ID, view.Revision, digest)
	if err != nil || !bytes.Equal(data, candidate) {
		t.Fatal("review did not return exact archive", err)
	}

	remote = pluginBundle(t, m, 1)
	if data, err := updates.Download(ctx, m.ID, view.Revision, digest); !errors.Is(err, plugins.ErrConflict) || len(data) != 0 {
		t.Fatal("substituted different bytes for reviewed digest", err)
	}

	saved, err := s.Get(ctx, m.ID)
	if err != nil || saved.Digest != view.Digest || saved.Revision != view.Revision || saved.State != view.State || saved.UpdatedAt != view.UpdatedAt {
		t.Fatal("check changed installation", saved, err)
	}

	remote = current

	status, err := updates.Check(ctx, m.ID, view.Revision)
	if err != nil || status.Available || status.Error != "" || status.Digest != "" || status.Version != "" {
		t.Fatal("manual refresh did not clear withdrawn update", status, err)
	}

	remote = nil
	now = now.Add(24 * time.Hour)

	if err := updates.Sweep(ctx); err != nil || calls != 5 {
		t.Fatal("missing daily check", err, calls)
	}

	restarted := newPluginUpdateService(s.store).WithFetcher(updates.fetch)
	restarted.now = updates.now

	if err := restarted.Sweep(ctx); err != nil || calls != 5 {
		t.Fatal("restart retried failed check early", err, calls)
	}

	list, err = restarted.List(ctx)
	if err != nil || len(list) != 1 || list[0].Error != "plugin.update_fetch_failed" || list[0].Available {
		t.Fatal("unexpected persisted diagnostic", list, err)
	}
}

func TestPluginUpdateRejectedCandidates(t *testing.T) {
	s, view, _ := updateFixture(t)
	m := view.Manifest
	wrong, older, incompatible := m, m, m
	wrong.ID, wrong.Version = "example.other", "2.0.0"
	older.Version = "1.8.0"
	incompatible.APIVersion = 2

	for _, tc := range []struct {
		data []byte
		want string
	}{
		{[]byte("invalid"), "plugin.update_invalid"},
		{pluginBundle(t, incompatible, 0), "plugin.update_invalid"},
		{pluginBundle(t, wrong, 0), "plugin.update_wrong_id"},
		{pluginBundle(t, m, 1), "plugin.update_republished"},
		{pluginBundle(t, older, 0), ""},
	} {
		s.Updates.WithFetcher(func(context.Context, string) ([]byte, error) { return tc.data, nil })

		status, err := s.Updates.Check(t.Context(), m.ID, view.Revision)
		if err != nil || status.Available || status.Digest != "" || status.Error != tc.want || status.Automatic {
			t.Errorf("expected no offer and diagnostic %q, got %+v, %v", tc.want, status, err)
		}
	}
}

func TestPluginUpdateManualAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		updates := newPluginUpdateService(nil)
		updates.gate <- struct{}{}

		start := time.Now()

		if _, err := updates.Check(t.Context(), "example.updates", "installed"); !errors.Is(err, plugins.ErrUpdateBusy) {
			t.Fatal("queued check", err)
		}

		if _, err := updates.Download(t.Context(), "example.updates", "installed", "candidate"); !errors.Is(err, plugins.ErrUpdateBusy) {
			t.Fatal("queued review", err)
		}

		if elapsed := time.Since(start); elapsed >= 15*time.Second {
			t.Fatal("queued requests waited for an entire publisher download", elapsed)
		}

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		if _, err := updates.Check(ctx, "example.updates", "installed"); !errors.Is(err, plugins.ErrUpdateTimeout) {
			t.Fatal("ignored shorter request deadline", err)
		}
	})
}

func TestPluginUpdateChangedDuringFetch(t *testing.T) {
	s, view, _ := updateFixture(t)
	m := view.Manifest
	m.Version = "2.0.0"
	data := pluginBundle(t, m, 0)

	s.Updates.WithFetcher(func(ctx context.Context, _ string) ([]byte, error) {
		if _, err := s.Update(ctx, m.ID, view.Revision, data); err != nil {
			t.Fatal(err)
		}

		return data, nil
	})

	if _, err := s.Updates.Check(t.Context(), m.ID, view.Revision); !errors.Is(err, plugins.ErrRevision) {
		t.Fatal("old check overwrote new release", err)
	}

	list, err := s.Updates.List(t.Context())
	if err != nil || len(list) != 1 || list[0].CheckedAt != 0 || list[0].Available {
		t.Fatal("stale status after concurrent replacement", list, err)
	}
}
