package auth

import (
	"sync"
	"time"
)

// Limiter counts events per key in a sliding window. It is in-memory: each
// server instance keeps its own counts.
type Limiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	events map[string][]time.Time
	now    func() time.Time
}

// NewLimiter allows up to limit events per window for each key.
func NewLimiter(limit int, window time.Duration) *Limiter {
	return &Limiter{limit: limit, window: window, events: map[string][]time.Time{}, now: time.Now}
}

// Exceeded reports whether key has already used up its allowance.
func (l *Limiter) Exceeded(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.prune(key)) >= l.limit
}

// Add records one event for key.
func (l *Limiter) Add(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events[key] = append(l.prune(key), l.now())
	if len(l.events) > 100_000 { // bound memory under a flood of distinct keys
		for k := range l.events {
			if len(l.prune(k)) == 0 {
				delete(l.events, k)
			}
		}
	}
}

// prune drops events older than the window and returns what is left.
func (l *Limiter) prune(key string) []time.Time {
	cutoff := l.now().Add(-l.window)
	ev := l.events[key]
	i := 0
	for i < len(ev) && !ev[i].After(cutoff) {
		i++
	}
	ev = ev[i:]
	if len(ev) == 0 {
		delete(l.events, key)
	} else {
		l.events[key] = ev
	}
	return ev
}
