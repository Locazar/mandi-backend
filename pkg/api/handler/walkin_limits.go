package handler

import (
	"sync"
	"time"
)

// windowLimiter allows at most max hits per key per window (fixed window).
// It lives in memory (the API runs as one replica) and is bounded: when it
// grows large it drops windows that have already ended.
type windowLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string]*windowHits
	now    func() time.Time
}

type windowHits struct {
	start time.Time
	n     int
}

func newWindowLimiter(max int, window time.Duration) *windowLimiter {
	return &windowLimiter{max: max, window: window, hits: map[string]*windowHits{}, now: time.Now}
}

func (l *windowLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.hits) > 20000 {
		for k, h := range l.hits {
			if now.Sub(h.start) >= l.window {
				delete(l.hits, k)
			}
		}
	}
	h := l.hits[key]
	if h == nil || now.Sub(h.start) >= l.window {
		l.hits[key] = &windowHits{start: now, n: 1}
		return true
	}
	if h.n >= l.max {
		return false
	}
	h.n++
	return true
}

// shortCache keeps one value per key for a few seconds, so many staff phones
// refreshing the same restaurant's board cost the database one read, not many.
type shortCache struct {
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]cacheEntry
	now func() time.Time
}

type cacheEntry struct {
	at  time.Time
	val any
}

func newShortCache(ttl time.Duration) *shortCache {
	return &shortCache{ttl: ttl, m: map[string]cacheEntry{}, now: time.Now}
}

func (c *shortCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || c.now().Sub(e.at) >= c.ttl {
		return nil, false
	}
	return e.val, true
}

func (c *shortCache) put(key string, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) > 5000 { // bounded: forget what has already expired
		for k, e := range c.m {
			if c.now().Sub(e.at) >= c.ttl {
				delete(c.m, k)
			}
		}
	}
	c.m[key] = cacheEntry{at: c.now(), val: v}
}

func (c *shortCache) drop(key string) {
	c.mu.Lock()
	delete(c.m, key)
	c.mu.Unlock()
}
