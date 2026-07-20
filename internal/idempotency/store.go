// Package idempotency provides an in-memory, TTL-bounded cache keyed by an
// Idempotency-Key header, so a client retrying the same request never causes
// a duplicate SMTP send. It survives process lifetime only — a container
// restart clears the dedup window, which is an accepted trade-off.
package idempotency

import (
	"context"
	"sync"
	"time"
)

// CachedResponse is the outcome of one Execute call, replayed verbatim to
// any future request presenting the same Idempotency-Key.
type CachedResponse struct {
	StatusCode  int
	Body        []byte
	ContentType string
}

type entry struct {
	result   *CachedResponse // nil while in-flight
	ready    chan struct{}   // closed once result is decided (or discarded as non-cacheable)
	expireAt time.Time       // only meaningful once result != nil
}

// Store is a mutex-guarded map of in-flight/cached entries plus a periodic
// reaper. The mutex only ever guards map bookkeeping — the caller-supplied
// work function runs fully unlocked, so distinct keys are never serialized
// against each other.
type Store struct {
	mu      sync.Mutex
	entries map[string]*entry
	ttl     time.Duration
	now     func() time.Time
	stopCh  chan struct{}
}

// New creates a Store with the given TTL and starts its background reaper.
// Call Close when done to stop the reaper goroutine.
func New(ttl time.Duration) *Store {
	s := &Store{
		entries: make(map[string]*entry),
		ttl:     ttl,
		now:     time.Now,
		stopCh:  make(chan struct{}),
	}
	go s.reapLoop(5 * time.Minute)
	return s
}

// Close stops the background reaper. Safe to call once.
func (s *Store) Close() {
	close(s.stopCh)
}

// Execute runs fn under de-duplication for the given idempotency key.
//
// An empty key bypasses the store entirely (every call executes fresh) —
// this is the default, documented behavior for callers who omit the header.
//
// Only 200/400/413 outcomes (deterministic results) are cached; 502/504
// (transient upstream failures) are discarded on completion so a genuine
// retry with the same key can actually re-attempt the send rather than
// replaying a stale failure for the rest of the TTL window.
//
// Concurrent calls with the same key: the first becomes the "owner" and
// runs fn; the rest block on the owner's completion and either replay its
// result or, if it turned out non-cacheable, race to become the new owner
// themselves. ctx governs only how long a waiter is willing to block — it
// is not passed to fn, so a dropped caller can't cut short the in-flight
// send that other waiters depend on.
func (s *Store) Execute(ctx context.Context, key string, fn func() *CachedResponse) (*CachedResponse, bool, error) {
	if key == "" {
		return fn(), false, nil
	}

	for {
		s.mu.Lock()
		e, exists := s.entries[key]
		if exists && e.result != nil {
			if s.now().Before(e.expireAt) {
				s.mu.Unlock()
				return e.result, true, nil
			}
			// Expired: treat as absent and fall through to claim ownership.
			delete(s.entries, key)
			exists = false
		}
		if exists {
			s.mu.Unlock()
			select {
			case <-e.ready:
				// Safe to read e.result without the lock: close(e.ready)
				// happens-after the write and happens-before this receive
				// unblocks (Go memory model guarantee on channel close).
				if e.result != nil {
					return e.result, true, nil
				}
				continue // owner's result wasn't cacheable; try to become owner
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}

		owned := &entry{ready: make(chan struct{})}
		s.entries[key] = owned
		s.mu.Unlock()

		result := fn()

		s.mu.Lock()
		if shouldCache(result.StatusCode) {
			owned.result = result
			owned.expireAt = s.now().Add(s.ttl)
		} else {
			delete(s.entries, key)
		}
		close(owned.ready)
		s.mu.Unlock()

		return result, false, nil
	}
}

func shouldCache(statusCode int) bool {
	switch statusCode {
	case 200, 400, 413:
		return true
	default:
		return false
	}
}

func (s *Store) reapLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.reap()
		case <-s.stopCh:
			return
		}
	}
}

func (s *Store) reap() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, e := range s.entries {
		if e.result != nil && !now.Before(e.expireAt) {
			delete(s.entries, k)
		}
	}
}
