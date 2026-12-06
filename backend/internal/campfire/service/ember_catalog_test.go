package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestCatalogCacheSharesRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		release := make(chan struct{})
		cache := catalogCache{load: func(ctx context.Context) (EmberCatalog, error) {
			calls++

			select {
			case <-ctx.Done():
				return EmberCatalog{}, ctx.Err()
			case <-release:
				return EmberCatalog{Commit: "snapshot"}, nil
			}
		}}
		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan error, 1)

		go func() { _, err := cache.get(ctx); first <- err }()

		synctest.Wait()

		second := make(chan EmberCatalog, 1)

		go func() { catalog, _ := cache.get(t.Context()); second <- catalog }()

		synctest.Wait()
		cancel()

		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled caller: %v", err)
		}

		close(release)

		if got := <-second; got.Commit != "snapshot" {
			t.Fatalf("other caller lost refresh: %+v", got)
		}

		for _, want := range []int{1, 2} {
			got, err := cache.get(t.Context())
			if err != nil || calls != want || got.Commit != "snapshot" {
				t.Fatalf("calls=%d catalog=%+v err=%v", calls, got, err)
			}

			time.Sleep(catalogTTL)
		}
	})
}

func TestCatalogCacheRetriesAfterError(t *testing.T) {
	calls := 0

	cache := catalogCache{load: func(context.Context) (EmberCatalog, error) {
		calls++
		if calls == 1 {
			return EmberCatalog{}, errors.New("unavailable")
		}

		return EmberCatalog{Commit: "new"}, nil
	}}
	if _, err := cache.get(t.Context()); err == nil {
		t.Fatal("expected upstream error")
	}

	if got, err := cache.get(t.Context()); err != nil || got.Commit != "new" {
		t.Fatalf("retry: %+v %v", got, err)
	}
}

func TestCatalogListsMetadataAtOneCommit(t *testing.T) {
	sha := strings.Repeat("a", 40)

	for _, tc := range []struct {
		name, listing string
		wantErr       bool
	}{
		{"definitions only", `{"tree":[{"path":"embers/valheim/ember.json","mode":"100644","type":"blob"},{"path":"embers/link/ember.json","mode":"120000","type":"blob"},{"path":"embers/valheim/art.webp","mode":"100644","type":"blob"},{"path":"elsewhere/game/ember.json","mode":"100644","type":"blob"}]}`, false},
		{"partial tree", `{"truncated":true,"tree":[]}`, true}, {"missing tree", `{}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: definitionTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				body := ""

				switch r.URL.String() {
				case catalogAPI + "ref/heads/main":
					body = `{"object":{"sha":"` + sha + `"}}`
				case catalogAPI + "trees/" + sha + "?recursive=1":
					body = tc.listing
				default:
					t.Fatalf("unexpected request: %s", r.URL)
				}

				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}

			got, err := listEmberCatalog(t.Context(), client)
			if calls != 2 || (err != nil) != tc.wantErr {
				t.Fatalf("calls=%d error=%v", calls, err)
			}

			if !tc.wantErr && (got.Commit != sha || len(got.Entries) != 1 || got.Entries[0] != (CatalogEntry{Slug: "valheim", PreviewURL: catalogRaw + sha + "/embers/valheim/ember.json", UpdateURL: catalogRaw + "main/embers/valheim/ember.json", ArtURL: catalogRaw + sha + "/embers/valheim/art.webp"})) {
				t.Fatalf("unexpected catalog: %+v", got)
			}
		})
	}
}
