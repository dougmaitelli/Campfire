package repository_test

import (
	"testing"
	"time"

	"campfire/internal/campfire/database"
	"campfire/internal/campfire/database/repository"
)

func TestPanelChangelogUpgradeAndConcurrentOpens(t *testing.T) {
	db, store, path := authStore(t)

	ctx := t.Context()
	if err := store.Setup(ctx, database.User{Username: "admin"}, database.UserSession{Hash: "setup"}); err != nil {
		t.Fatal(err)
	}

	// Simulate an installation predating changelog tracking.
	if err := db.ORM().Migrator().DropTable(&database.PanelRelease{}); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Exec("UPDATE schema_migrations SET version = 33").Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	open := func() *repository.AuthRepository {
		t.Helper()

		conn, err := database.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = conn.Close() })

		return repository.NewAuthRepository(conn.ORM())
	}

	now := time.Unix(1000, 0)
	results := make(chan string, 2)

	for tab, browser := range map[string]*repository.AuthRepository{"a": open(), "b": open()} {
		go func() {
			reserved, err := browser.ReserveChangelog(ctx, 1, "v1.9.0", tab, now)
			if err != nil {
				t.Error(err)
			}

			if !reserved {
				tab = ""
			}

			results <- tab
		}()
	}

	first, second := <-results, <-results
	if (first == "") == (second == "") {
		t.Fatal("expected exactly one browser to receive the upgrade")
	}

	reopened := open()
	winner := first + second
	reserve := func(tab string, at time.Time, want bool) {
		t.Helper()

		if got, err := reopened.ReserveChangelog(ctx, 1, "v1.9.0", tab, at); err != nil || got != want {
			t.Fatalf("%s: reserved=%t, err=%v", tab, got, err)
		}
	}

	renewal := now.Add(repository.ChangelogLease / 2)
	reserve(winner, renewal, true)
	reserve("c", now.Add(repository.ChangelogLease), false)
	reserve("c", renewal.Add(repository.ChangelogLease), true)

	if err := reopened.AcknowledgeChangelog(ctx, 1, "v1.9.0", winner); err != nil {
		t.Fatal(err)
	}

	now = renewal.Add(repository.ChangelogLease)
	reserve("c", now, true)

	if err := reopened.AcknowledgeChangelog(ctx, 1, "v1.9.0", "c"); err != nil {
		t.Fatal(err)
	}

	reopened = open()

	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"v1.9.0", false}, {"v1.8.0", false}, {"v1.9.0", false},
		{"v1.10.0-rc.1", true}, {"v1.10.0", true}, {"v1.10.0", false},
	} {
		if got, err := reopened.ReserveChangelog(ctx, 1, tc.version, "c", now); err != nil || got != tc.want {
			t.Fatalf("%s: reserved=%t, err=%v", tc.version, got, err)
		}

		if tc.want {
			if err := reopened.AcknowledgeChangelog(ctx, 1, tc.version, "c"); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPanelChangelogUnknownBaseline(t *testing.T) {
	db, store, _ := authStore(t)
	ctx := t.Context()

	if err := store.Setup(ctx, database.User{Username: "admin"}, database.UserSession{Hash: "setup"}); err != nil {
		t.Fatal(err)
	}

	if err := db.ORM().Model(&database.PanelRelease{}).Where("id = 1").Update("version", "local").Error; err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1000, 0)
	if ok, err := store.ReserveChangelog(ctx, 1, "v1.0.0", "a", now); err != nil || !ok {
		t.Fatal("custom build suppressed the release", err)
	}

	if err := store.AcknowledgeChangelog(ctx, 1, "v1.0.0", "a"); err != nil {
		t.Fatal(err)
	}

	if ok, err := store.ReserveChangelog(ctx, 1, "v1.0.0", "a", now); err != nil || ok {
		t.Fatal("acknowledged release shown again", err)
	}
}
