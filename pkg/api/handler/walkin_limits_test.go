package handler

import (
	"testing"
	"time"
)

func TestWindowLimiter(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	l := newWindowLimiter(3, time.Minute)
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if !l.allow("a") {
			t.Fatalf("hit %d should pass", i)
		}
	}
	if l.allow("a") {
		t.Fatal("4th hit in the window must be refused")
	}
	if !l.allow("b") {
		t.Fatal("another key is independent")
	}
	now = now.Add(61 * time.Second)
	if !l.allow("a") {
		t.Fatal("a new window starts after it ends")
	}
}

func TestWindowLimiterStaysBounded(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	l := newWindowLimiter(1, time.Minute)
	l.now = func() time.Time { return now }
	for i := 0; i < 20001; i++ {
		l.allow(string(rune(i)) + "x")
	}
	now = now.Add(2 * time.Minute)
	l.allow("trigger")
	if len(l.hits) > 5 {
		t.Fatalf("expired windows must be dropped, have %d", len(l.hits))
	}
}

func TestShortCache(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	c := newShortCache(4 * time.Second)
	c.now = func() time.Time { return now }
	if _, ok := c.get("shop"); ok {
		t.Fatal("empty cache")
	}
	c.put("shop", 1)
	if v, ok := c.get("shop"); !ok || v != 1 {
		t.Fatal("fresh value is served")
	}
	c.drop("shop")
	if _, ok := c.get("shop"); ok {
		t.Fatal("dropped value is gone")
	}
	c.put("shop", 2)
	now = now.Add(5 * time.Second)
	if _, ok := c.get("shop"); ok {
		t.Fatal("expired value must not be served")
	}
}
