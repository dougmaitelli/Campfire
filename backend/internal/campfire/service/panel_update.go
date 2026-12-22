package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"campfire/internal/shared/buildinfo"
	"campfire/internal/shared/sparkrelease"
)

const (
	panelLatestRelease = "https://api.github.com/repos/dougmaitelli/Campfire/releases/latest"
	panelCheckInterval = time.Hour
	panelReleaseSize   = 256 << 10
)

// PanelUpdateService checks for newer stable releases of the running panel.
type PanelUpdateService struct {
	client  *http.Client
	current string
	next    int64 // Owned by the scheduler's single sweep worker.

	mu        sync.RWMutex
	available string
}

// NewPanelUpdateService creates an empty, process-local release cache.
func NewPanelUpdateService() *PanelUpdateService {
	return &PanelUpdateService{client: githubMetadataClient, current: buildinfo.Version}
}

// AvailableVersion reads the last completed check without waiting for GitHub.
func (s *PanelUpdateService) AvailableVersion() string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.available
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

// Sweep checks tagged builds at startup and hourly, including after failures.
func (s *PanelUpdateService) Sweep(ctx context.Context) error {
	now := time.Now().Unix()
	if now < s.next || !panelReleaseTag(s.current) {
		return nil
	}

	s.next = now + int64(panelCheckInterval/time.Second)

	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	var release struct {
		Tag        string `json:"tag_name"`
		Draft      *bool  `json:"draft"`
		Prerelease *bool  `json:"prerelease"`
	}

	err := githubJSON(ctx, s.client, panelLatestRelease, panelReleaseSize, &release)

	var available string
	if err == nil && release.Draft != nil && !*release.Draft && release.Prerelease != nil && !*release.Prerelease &&
		!strings.Contains(release.Tag, "-") && panelReleaseTag(release.Tag) && sparkrelease.Newer(s.current, release.Tag) {
		available = release.Tag
	}

	s.mu.Lock()
	s.available = available
	s.mu.Unlock()

	if err != nil {
		return fmt.Errorf("check panel release: %w", err)
	}

	return nil
}
