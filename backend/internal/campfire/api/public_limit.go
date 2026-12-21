package api

import (
	"sync"
	"time"
)

// Each anonymous service has a separate global budget, without trusting
// forwarded addresses or retaining a map keyed by attacker-controlled input.
type publicRequestLimit struct {
	mu     sync.Mutex
	window time.Time
	count  int
	slots  chan struct{}
}

func newPublicRequestLimit() *publicRequestLimit {
	return &publicRequestLimit{slots: make(chan struct{}, 16)}
}

func (l *publicRequestLimit) acquire() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	if now.Sub(l.window) >= time.Second {
		l.window = now
		l.count = 0
	}

	if l.count >= 100 {
		return false
	}

	l.count++

	select {
	case l.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *publicRequestLimit) release() { <-l.slots }
