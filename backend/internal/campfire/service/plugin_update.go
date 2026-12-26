package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"campfire/internal/campfire/database/repository"
	"campfire/internal/campfire/plugins"
)

// PluginUpdateService inspects packages without publishing or executing them.
type PluginUpdateService struct {
	store *repository.PluginRepository
	fetch func(context.Context, string) ([]byte, error)
	now   func() time.Time
	gate  chan struct{}
}

func newPluginUpdateService(store *repository.PluginRepository) *PluginUpdateService {
	return &PluginUpdateService{store: store, fetch: fetchPluginUpdate, now: time.Now, gate: make(chan struct{}, 1)}
}

// WithFetcher supplies a package source for isolated development fixtures.
func (s *PluginUpdateService) WithFetcher(fetch func(context.Context, string) ([]byte, error)) *PluginUpdateService {
	s.fetch = fetch
	return s
}

// List returns saved results and consent without contacting publishers.
func (s *PluginUpdateService) List(ctx context.Context) ([]plugins.UpdateStatus, error) {
	return s.store.ListUpdates(ctx)
}

// SetAutomatic changes daily checks for the reviewed installation's URL.
func (s *PluginUpdateService) SetAutomatic(ctx context.Context, id, revision string, automatic bool) (plugins.UpdateStatus, error) {
	return s.store.SetUpdateChecks(ctx, id, revision, automatic)
}

// Sweep never contacts a publisher just because a package declared its URL.
func (s *PluginUpdateService) Sweep(ctx context.Context) error {
	items, err := s.List(ctx)
	if err != nil {
		return fmt.Errorf("list plugin updates: %w", err)
	}

	for _, item := range items {
		if !item.Automatic || !updateDue(s.now(), item.CheckedAt) {
			continue
		}

		_, _, err := s.check(ctx, item.ID, item.Revision, true, "")
		// An administrator may have replaced or removed the source since List.
		if err != nil && !errors.Is(err, plugins.ErrConflict) && !errors.Is(err, plugins.ErrNotFound) && !errors.Is(err, plugins.ErrInvalid) {
			return fmt.Errorf("check plugin updates: %w", err)
		}
	}

	return nil
}

// Check refreshes a single source regardless of consent for scheduled checks.
func (s *PluginUpdateService) Check(ctx context.Context, id, revision string) (plugins.UpdateStatus, error) {
	status, _, err := s.manual(ctx, id, revision, "")
	return status, err
}

// Download rechecks the publisher and releases only the exact candidate the
// administrator selected. A changed candidate needs a new review.
func (s *PluginUpdateService) Download(ctx context.Context, id, revision, digest string) ([]byte, error) {
	if digest == "" {
		return nil, plugins.ErrInvalid
	}

	status, data, err := s.manual(ctx, id, revision, digest)
	if err != nil {
		return nil, err
	}

	if status.Digest != digest {
		return nil, plugins.ErrConflict
	}

	return data, nil
}

// Leave room under the browser's 35s deadline for the request and response.
// This budget includes admission, the 15s publisher fetch, validation and SQL.
func (s *PluginUpdateService) manual(ctx context.Context, id, revision, digest string) (plugins.UpdateStatus, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	status, data, err := s.check(ctx, id, revision, false, digest)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return plugins.UpdateStatus{}, nil, plugins.ErrUpdateTimeout
	}

	return status, data, err
}

func (s *PluginUpdateService) check(ctx context.Context, id, revision string, scheduled bool, digest string) (plugins.UpdateStatus, []byte, error) {
	var busy <-chan time.Time
	if !scheduled {
		busy = time.After(3 * time.Second)
	}

	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-busy:
		return plugins.UpdateStatus{}, nil, plugins.ErrUpdateBusy
	case <-ctx.Done():
		return plugins.UpdateStatus{}, nil, ctx.Err()
	}

	// Re-read after waiting: a manual refresh, replacement or consent change
	// may have made the scheduler's snapshot obsolete.
	source, err := s.store.UpdateSource(ctx, id)
	if err != nil {
		return plugins.UpdateStatus{}, nil, err
	}

	if source.Revision != revision {
		return plugins.UpdateStatus{}, nil, plugins.ErrRevision
	}

	if digest != "" && digest != source.Digest {
		return plugins.UpdateStatus{}, nil, plugins.ErrConflict
	}

	if scheduled && (!source.Automatic || !updateDue(s.now(), source.CheckedAt)) {
		return source.UpdateStatus, nil, nil
	}

	data, fetchErr := s.fetch(ctx, source.Manifest.UpdateURL)
	source.Available, source.Version, source.Digest, source.Error = false, "", "", ""

	if fetchErr != nil {
		// Transport errors can contain private URLs and remote response data.
		source.Error = "plugin.update_fetch_failed"
	} else {
		candidate, err := parsePlugin(ctx, data)
		switch {
		case err != nil:
			source.Error = "plugin.update_invalid"
		case candidate.Manifest.ID != source.ID:
			source.Error = "plugin.update_wrong_id"
		case candidate.Manifest.Newer(source.Manifest):
			source.Available = true
			source.Version, source.Digest = candidate.Manifest.Version, candidate.Digest
		case candidate.Manifest.Version == source.Manifest.Version && candidate.Digest != source.InstalledDigest:
			source.Error = "plugin.update_republished"
		}
	}

	if err := ctx.Err(); err != nil {
		return plugins.UpdateStatus{}, nil, err
	}

	source.CheckedAt = s.now().Unix()

	status, err := s.store.SaveUpdate(ctx, source)
	if err != nil {
		return plugins.UpdateStatus{}, nil, err
	}

	return status, data, nil
}
