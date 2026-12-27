package service

import (
	"context"
	"sync"
	"time"

	"campfire/internal/campfire/database/repository"
)

// ActivityService coordinates recurring work, retained execution history and audits.
type ActivityService struct {
	Store     *repository.ActivityRepository
	Retention HistoryRetention
	lifecycle *ServerLifecycleService
	auth      *AuthService
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	mu        sync.Mutex
	active    map[string]bool
	checking  map[string]bool
}

// NewActivityService constructs the single-panel scheduler without starting background work.
func NewActivityService(store *repository.ActivityRepository, lifecycle *ServerLifecycleService, auth *AuthService) *ActivityService {
	return &ActivityService{
		Store: store, lifecycle: lifecycle, auth: auth,
		active: make(map[string]bool), checking: make(map[string]bool),
	}
}

// Start recovers interrupted records and starts bounded background processing.
func (s *ActivityService) Start(ctx context.Context) error {
	if err := s.Retention.Validate(); err != nil {
		return err
	}

	if err := s.Store.Recover(ctx, time.Now()); err != nil {
		return err
	}

	ctx, s.cancel = context.WithCancel(ctx)
	// Admission and replay receipts expire even when all history is retained.
	s.wg.Add(2)
	go s.maintainHistory(ctx)
	go s.pollActivity(ctx)

	return nil
}

// Close stops polling and waits for bounded dispatch requests, leaving recoverable state.
func (s *ActivityService) Close() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}
