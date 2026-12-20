package auth

// ratelimit.go — a small in-memory sliding-window limiter keyed by (action, IP, email). One API
// instance serves PreBell, so process memory is enough.

import (
	"sync"
	"time"
)

type rateLimiter struct {
	mu    sync.Mutex
	now   func() time.Time
	hits  map[string][]time.Time
	calls int
}

func newRateLimiter(now func() time.Time) *rateLimiter {
	return &rateLimiter{now: now, hits: map[string][]time.Time{}}
}

// allow records one hit for key and reports whether it is within limit hits per window.
func (l *rateLimiter) allow(key string, limit int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cut := now.Add(-window)
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	ok := len(kept) < limit
	if ok {
		kept = append(kept, now)
	}
	l.hits[key] = kept
	if l.calls++; l.calls%1000 == 0 {
		l.sweep(now.Add(-time.Hour))
	}
	return ok
}

func (l *rateLimiter) sweep(before time.Time) {
	for k, ts := range l.hits {
		if len(ts) == 0 || ts[len(ts)-1].Before(before) {
			delete(l.hits, k)
		}
	}
}
