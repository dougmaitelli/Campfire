package service

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"campfire/internal/shared/buildinfo"
	"campfire/internal/shared/sparkrelease"
)

const (
	panelLatestRelease = "https://api.github.com/repos/dougmaitelli/Campfire/releases/latest"
	panelReleaseTTL    = time.Hour
	panelReleaseSize   = 256 << 10
)

var officialPanelReleases = panelReleaseCache{client: githubMetadataClient}

type panelReleaseCache struct {
	client *http.Client
	mu     sync.Mutex
	check  *panelReleaseCheck
}

type panelReleaseCheck struct {
	done    chan struct{}
	expires time.Time
	tag     string
}

// AvailablePanelVersion returns a newer stable release tag, or an empty string
// when none is known. Untagged builds do not contact GitHub.
func AvailablePanelVersion(ctx context.Context) string {
	return officialPanelReleases.available(ctx, buildinfo.Version)
}

// Package builds use v-prefixed SemVer tags, without build metadata.
func panelReleaseTag(tag string) bool {
	if len(tag) > 64 || !strings.HasPrefix(tag, "v") || strings.Contains(tag, "+") || !sparkrelease.ValidVersion(tag) {
		return false
	}

	if _, pre, ok := strings.Cut(tag, "-"); ok {
		for id := range strings.SplitSeq(pre, ".") {
			if id == "" || len(id) > 1 && id[0] == '0' && strings.Trim(id, "0123456789") == "" {
				return false
			}
		}
	}

	return true
}

func (c *panelReleaseCache) available(ctx context.Context, current string) string {
	if !panelReleaseTag(current) || ctx.Err() != nil {
		return ""
	}

	c.mu.Lock()

	check := c.check
	if check == nil || !check.expires.IsZero() && !time.Now().Before(check.expires) {
		check = &panelReleaseCheck{done: make(chan struct{})}
		c.check = check
		// A navigation or logout must not cancel the shared refresh.
		go c.refresh(check)
	}

	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return ""
	case <-check.done:
		if sparkrelease.Newer(current, check.tag) {
			return check.tag
		}

		return ""
	}
}

func (c *panelReleaseCache) refresh(check *panelReleaseCheck) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	var release struct {
		Tag        string `json:"tag_name"`
		Draft      *bool  `json:"draft"`
		Prerelease *bool  `json:"prerelease"`
	}

	err := githubJSON(ctx, c.client, panelLatestRelease, panelReleaseSize, &release)
	if err == nil && release.Draft != nil && !*release.Draft && release.Prerelease != nil && !*release.Prerelease && !strings.Contains(release.Tag, "-") && panelReleaseTag(release.Tag) {
		check.tag = release.Tag
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Failures expire too; an upstream outage must not turn into a request per admin.
	check.expires = time.Now().Add(panelReleaseTTL)
	close(check.done)
}
