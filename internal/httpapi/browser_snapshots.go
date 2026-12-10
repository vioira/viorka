package httpapi

import (
	"context"
	"sync"
	"time"
)

// The hub wakes subscribers. Readers of the same projection and revision share
// one immutable result, including readers that arrive while it is being built.
// The short lifetime coalesces independently phased socket ticks. Deadlines
// from rolling windows can shorten it further.
type browserSnapshots[K comparable, V any] struct {
	mu    sync.Mutex
	items map[K]*browserSnapshot[V]
}

type browserSnapshot[V any] struct {
	ready   chan struct{}
	version uint64
	until   time.Time
	value   V
}

func (s *browserSnapshots[K, V]) read(ctx context.Context, key K, version uint64, now time.Time, build func() (V, time.Time, error)) (V, error) {
	for {
		s.mu.Lock()
		if entry := s.items[key]; entry != nil {
			if entry.ready != nil {
				done := entry.ready
				s.mu.Unlock()
				select {
				case <-done:
					continue
				case <-ctx.Done():
					var zero V
					return zero, ctx.Err()
				}
			}
			if version == entry.version && now.Before(entry.until) {
				result := entry.value
				s.mu.Unlock()
				return result, nil
			}
		}
		if s.items == nil {
			s.items = make(map[K]*browserSnapshot[V])
		}
		// Busy builders belong to at most the bounded number of open sockets.
		// Evict completed entries first, including projections no longer viewed.
		if s.items[key] == nil && len(s.items) >= 32 {
			var oldestKey K
			var oldest *browserSnapshot[V]
			for k, e := range s.items {
				if e.ready == nil && (oldest == nil || e.until.Before(oldest.until)) {
					oldestKey, oldest = k, e
				}
			}
			if oldest == nil {
				s.mu.Unlock()
				result, _, err := build()
				return result, err
			}
			delete(s.items, oldestKey)
		}
		e := &browserSnapshot[V]{ready: make(chan struct{}), version: version}
		s.items[key] = e
		s.mu.Unlock()
		result, expiry, err := build()
		s.mu.Lock()
		close(e.ready)
		e.ready = nil
		if err != nil {
			delete(s.items, key)
		} else {
			e.value, e.until = result, now.Add(time.Second)
			if !expiry.IsZero() && expiry.Before(e.until) {
				e.until = expiry
			}
		}
		s.mu.Unlock()
		return result, err
	}
}
