package service

import (
	"context"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/validation"
)

// EmberUpdateStore persists check results across panel restarts.
type EmberUpdateStore interface {
	List(context.Context) ([]model.EmberUpdate, error)
	Save(context.Context, model.EmberUpdate) error
}

// EmberUpdateService checks remote definitions without changing pinned revisions.
type EmberUpdateService struct {
	Embers *EmberService
	Store  EmberUpdateStore
	fetch  func(context.Context, string, ImportOptions) (EmberPreview, error)
	now    func() time.Time
	gate   chan struct{}
}

// NewEmberUpdateService creates a daily update checker.
func NewEmberUpdateService(embers *EmberService, store EmberUpdateStore) *EmberUpdateService {
	return &EmberUpdateService{Embers: embers, Store: store, fetch: FetchEmberURL, now: time.Now, gate: make(chan struct{}, 1)}
}

// WithFetcher supplies a transport for isolated development fixtures.
func (s *EmberUpdateService) WithFetcher(fetch func(context.Context, string, ImportOptions) (EmberPreview, error)) *EmberUpdateService {
	s.fetch = fetch
	return s
}

func emberUpdateURL(ember model.Ember) string {
	if ember.UpdateURL != "" {
		return ember.UpdateURL
	}

	if ember.Origin != nil {
		return ember.Origin.UpdateURL
	}

	return ""
}

// fingerprint compares parsed definitions so formatting and object key order do not count as updates.
func emberFingerprint(ember model.Ember) string { return model.EmberHash(ember) }

// Check refreshes one revision's status and returns the downloaded preview.
func (s *EmberUpdateService) Check(ctx context.Context, id string) (model.EmberUpdate, EmberPreview, error) {
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-ctx.Done():
		return model.EmberUpdate{}, EmberPreview{}, ctx.Err()
	}

	return s.check(ctx, id)
}

func (s *EmberUpdateService) check(ctx context.Context, id string) (model.EmberUpdate, EmberPreview, error) {
	ember, err := s.Embers.Get(ctx, id)
	if err != nil {
		return model.EmberUpdate{}, EmberPreview{}, err
	}

	address := emberUpdateURL(ember)
	if address == "" {
		return model.EmberUpdate{}, EmberPreview{}, validation.Detail(ErrInvalidEmber, "ember.update.missing_url")
	}

	preview, fetchErr := s.fetch(ctx, address, ImportOptions{})

	item := model.EmberUpdate{EmberID: id, CheckedAt: s.now().UTC().Unix()}
	if fetchErr != nil {
		item.Diagnostic, item.Error = fetchErr, fetchErr.Error()
	} else if preview.Ember == nil || len(preview.Errors) > 0 {
		item.Diagnostic = validation.New("ember.update.incompatible_definition")
		item.Error = item.Diagnostic.Error()
	} else {
		item.Available = emberFingerprint(ember) != emberFingerprint(*preview.Ember)
	}

	if err := s.Store.Save(ctx, item); err != nil {
		return item, preview, err
	}

	return item, preview, nil
}

func emberUpdateDue(now time.Time, last model.EmberUpdate) bool {
	if last.Error != "" {
		return now.Sub(time.Unix(last.CheckedAt, 0)) >= updateSweepInterval
	}

	return updateDue(now, last.CheckedAt)
}

// Sweep checks due revisions, including never-checked imports.
func (s *EmberUpdateService) Sweep(ctx context.Context) error {
	items, err := s.Embers.List(ctx)
	if err != nil {
		return err
	}

	checks, err := s.Store.List(ctx)
	if err != nil {
		return err
	}

	previous := make(map[string]model.EmberUpdate, len(checks))
	for _, item := range checks {
		previous[item.EmberID] = item
	}

	for _, ember := range items {
		if err := ctx.Err(); err != nil {
			return err
		}

		if emberUpdateURL(ember) == "" || !emberUpdateDue(s.now(), previous[ember.ID]) {
			continue
		}

		if _, _, err := s.Check(ctx, ember.ID); err != nil {
			return err
		}
	}

	return nil
}
