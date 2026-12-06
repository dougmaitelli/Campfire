package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"sync"
	"time"
)

const catalogAPI = "https://api.github.com/repos/dougmaitelli/campfire-embers/git/"
const catalogRaw = "https://raw.githubusercontent.com/dougmaitelli/campfire-embers/"
const catalogBranch = "main"

var catalogFile = regexp.MustCompile(`^embers/([a-z0-9]+(?:-[a-z0-9]+)*)/ember\.json$`)
var catalogCommit = regexp.MustCompile(`^[a-f0-9]{40}$`)

// CatalogEntry points to reviewed bytes separately from the moving update source.
type CatalogEntry struct {
	Slug       string `json:"slug"`
	ArtURL     string `json:"art_url,omitempty"`
	PreviewURL string `json:"preview_url"`
	UpdateURL  string `json:"update_url"`
}

// EmberCatalog is a browse-only snapshot of the official repository.
type EmberCatalog struct {
	Commit  string         `json:"commit"`
	Entries []CatalogEntry `json:"entries"`
}

const catalogTTL = 5 * time.Minute

var officialCatalog = catalogCache{load: func(ctx context.Context) (EmberCatalog, error) {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return listEmberCatalog(ctx, client)
}}

type catalogRefresh struct {
	done    chan struct{}
	catalog EmberCatalog
	err     error
}

type catalogCache struct {
	mu      sync.Mutex
	load    func(context.Context) (EmberCatalog, error)
	catalog EmberCatalog
	expires time.Time
	refresh *catalogRefresh
}

// OfficialEmberCatalog reads Git metadata only; it never reads definitions or writes panel state.
func OfficialEmberCatalog(ctx context.Context) (EmberCatalog, error) {
	return officialCatalog.get(ctx)
}

func (c *catalogCache) get(ctx context.Context) (EmberCatalog, error) {
	if err := ctx.Err(); err != nil {
		return EmberCatalog{}, err
	}

	c.mu.Lock()
	if time.Now().Before(c.expires) {
		catalog := c.catalog
		c.mu.Unlock()

		return catalog, nil
	}

	r := c.refresh
	if r == nil {
		r = &catalogRefresh{done: make(chan struct{})}
		c.refresh = r
		// A browser closing its dialog must not cancel another browser's refresh.
		go c.reload(context.WithoutCancel(ctx), r)
	}
	c.mu.Unlock()

	select {
	case <-r.done:
		return r.catalog, r.err
	case <-ctx.Done():
		return EmberCatalog{}, ctx.Err()
	}
}

func (c *catalogCache) reload(ctx context.Context, r *catalogRefresh) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	r.catalog, r.err = c.load(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()

	if r.err == nil {
		c.catalog = r.catalog
		c.expires = time.Now().Add(catalogTTL)
	}

	c.refresh = nil

	close(r.done)
}

func catalogJSON(ctx context.Context, client *http.Client, path string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, catalogAPI+path, nil)
	if err != nil {
		return err
	}

	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("catalog returned HTTP %d", resp.StatusCode)
	}

	const limit = 4 << 20

	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}

	if len(raw) > limit {
		return errors.New("catalog response too large")
	}

	return json.Unmarshal(raw, target)
}

func listEmberCatalog(ctx context.Context, client *http.Client) (EmberCatalog, error) {
	var (
		ref struct {
			Object struct {
				SHA string `json:"sha"`
			} `json:"object"`
		}
		catalog EmberCatalog
	)
	if err := catalogJSON(ctx, client, "ref/heads/"+catalogBranch, &ref); err != nil {
		return catalog, err
	}

	if !catalogCommit.MatchString(ref.Object.SHA) {
		return catalog, errors.New("invalid catalog commit")
	}

	var listing struct {
		Truncated bool                                `json:"truncated"`
		Tree      []struct{ Path, Mode, Type string } `json:"tree"`
	}
	if err := catalogJSON(ctx, client, "trees/"+ref.Object.SHA+"?recursive=1", &listing); err != nil {
		return catalog, err
	}

	if listing.Truncated || listing.Tree == nil {
		return catalog, errors.New("incomplete catalog tree")
	}

	catalog.Commit = ref.Object.SHA
	catalog.Entries = []CatalogEntry{}

	files := make(map[string]bool)
	for _, item := range listing.Tree {
		files[item.Path] = item.Type == "blob" && (item.Mode == "100644" || item.Mode == "100755")
	}

	for _, item := range listing.Tree {
		match := catalogFile.FindStringSubmatch(item.Path)
		if match == nil || !files[item.Path] {
			continue
		}

		suffix := "/" + item.Path
		entry := CatalogEntry{Slug: match[1], PreviewURL: catalogRaw + catalog.Commit + suffix, UpdateURL: catalogRaw + catalogBranch + suffix}

		if art := path.Join(path.Dir(item.Path), "art.webp"); files[art] {
			entry.ArtURL = catalogRaw + catalog.Commit + "/" + art
		}

		catalog.Entries = append(catalog.Entries, entry)
	}

	return catalog, nil
}
