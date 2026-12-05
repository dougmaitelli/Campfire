package service

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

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
