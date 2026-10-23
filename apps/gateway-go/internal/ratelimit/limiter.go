// Package ratelimit implements a fixed-window rate limiter.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter enforces a maximum number of requests per subject per window.
type Limiter struct {
	mu           sync.Mutex
	window       time.Duration
	maxRequests  int
	counters     map[string]*windowCounter
	lastPrunedAt time.Time
}

type windowCounter struct {
	count   int
	resetAt time.Time
}

// New creates a rate limiter.
func New(window time.Duration, maxRequests int) *Limiter {
	return &Limiter{
		window:      window,
		maxRequests: maxRequests,
		counters:    make(map[string]*windowCounter),
	}
}

// Allow checks whether the subject may proceed. Returns true if allowed.
func (l *Limiter) Allow(subject string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	if now.Sub(l.lastPrunedAt) >= l.window {
		for identity, counter := range l.counters {
			if !now.Before(counter.resetAt) {
				delete(l.counters, identity)
			}
		}
		l.lastPrunedAt = now
	}
	c, ok := l.counters[subject]
	if !ok || now.After(c.resetAt) {
		l.counters[subject] = &windowCounter{count: 1, resetAt: now.Add(l.window)}
		return true
	}
	if c.count >= l.maxRequests {
		return false
	}
	c.count++
	return true
}
