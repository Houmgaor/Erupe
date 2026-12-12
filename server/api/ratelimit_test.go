package api

import (
	"sync"
	"testing"
	"time"
)

func TestRateLimiterAllow(t *testing.T) {
	l := newRateLimiter(2, time.Hour)
	for i := 0; i < 2; i++ {
		if !l.Allow("u1") {
			t.Fatalf("hit %d should pass", i)
		}
	}
	if l.Allow("u1") {
		t.Error("third hit should be refused")
	}
	if !l.Allow("u2") {
		t.Error("limits are per key: another key should pass")
	}
}

func TestRateLimiterWindowReset(t *testing.T) {
	l := newRateLimiter(1, time.Hour)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }

	if !l.Allow("u1") {
		t.Fatal("first hit should pass")
	}
	if l.Allow("u1") {
		t.Fatal("second hit in window should be refused")
	}
	now = now.Add(time.Hour)
	if !l.Allow("u1") {
		t.Error("hit after the window should pass")
	}
}

func TestRateLimiterSweepsExpiredEntries(t *testing.T) {
	l := newRateLimiter(1, time.Hour)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }

	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
	}
	now = now.Add(2 * time.Hour)
	l.Allow("d")

	if len(l.entries) != 1 {
		t.Errorf("entries = %d, want 1 after sweep", len(l.entries))
	}
}

func TestRateLimiterUnlimited(t *testing.T) {
	l := newRateLimiter(0, time.Hour)
	for i := 0; i < 100; i++ {
		if !l.Allow("u1") {
			t.Fatalf("hit %d refused with limit 0 (unlimited)", i)
		}
	}
	if got := l.Remaining("u1"); got != -1 {
		t.Errorf("Remaining = %d, want -1 for unlimited", got)
	}
}

func TestRateLimiterRemaining(t *testing.T) {
	l := newRateLimiter(3, time.Hour)
	if got := l.Remaining("u1"); got != 3 {
		t.Errorf("Remaining before hits = %d, want 3", got)
	}
	l.Allow("u1")
	if got := l.Remaining("u1"); got != 2 {
		t.Errorf("Remaining after one hit = %d, want 2", got)
	}
}

func TestRateLimiterConcurrent(t *testing.T) {
	l := newRateLimiter(50, time.Hour)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Allow("shared") {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 50 {
		t.Errorf("allowed = %d, want exactly 50", allowed)
	}
}
