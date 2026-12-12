package api

import (
	"sync"
	"time"
)

// rateLimiter is a fixed-window counter per key, used to cap the save export
// endpoints per account. The zero limit disables the check entirely.
//
// Keys are user IDs, so the map is bounded by the number of accounts that
// call the endpoint within one window; expired windows are swept on every
// Allow so it cannot grow with time.
type rateLimiter struct {
	mu      sync.Mutex
	window  time.Duration
	limit   int
	now     func() time.Time // injectable for tests
	entries map[string]*rateLimitEntry
}

type rateLimitEntry struct {
	start time.Time
	count int
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		window:  window,
		limit:   limit,
		now:     time.Now,
		entries: make(map[string]*rateLimitEntry),
	}
}

// Allow records one hit for key and reports whether it is within the limit.
func (l *rateLimiter) Allow(key string) bool {
	if l.limit <= 0 {
		return true
	}
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	for k, e := range l.entries {
		if now.Sub(e.start) >= l.window {
			delete(l.entries, k)
		}
	}

	e, ok := l.entries[key]
	if !ok {
		l.entries[key] = &rateLimitEntry{start: now, count: 1}
		return true
	}
	if e.count >= l.limit {
		return false
	}
	e.count++
	return true
}

// Remaining returns how many hits key has left in the current window.
func (l *rateLimiter) Remaining(key string) int {
	if l.limit <= 0 {
		return -1 // unlimited
	}
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	e, ok := l.entries[key]
	if !ok || now.Sub(e.start) >= l.window {
		return l.limit
	}
	if left := l.limit - e.count; left > 0 {
		return left
	}
	return 0
}
