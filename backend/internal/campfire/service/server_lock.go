package service

import (
	"context"
	"sync"
)

// ServerLockManager serializes operations per server without blocking unrelated servers.
// The zero value is ready for use. Delivery and lifecycle must share this instance.
type ServerLockManager struct {
	lockMu sync.Mutex
	locks  map[string]*deliveryLock
}

type deliveryLock struct {
	gate  chan struct{}
	users int
}

func (s *ServerLockManager) lockServer(ctx context.Context, id string) (func(), error) {
	s.lockMu.Lock()
	if s.locks == nil {
		s.locks = make(map[string]*deliveryLock)
	}

	lock := s.locks[id]
	if lock == nil {
		lock = &deliveryLock{gate: make(chan struct{}, 1)}
		s.locks[id] = lock
	}

	lock.users++
	s.lockMu.Unlock()

	drop := func() {
		s.lockMu.Lock()

		lock.users--
		if lock.users == 0 {
			delete(s.locks, id)
		}
		s.lockMu.Unlock()
	}

	select {
	case lock.gate <- struct{}{}:
		return func() { <-lock.gate; drop() }, nil
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}
