package cache

import (
	"testing"

	"jsondb/internal/engine/fsstore"
)

func TestCachePutGet(t *testing.T) {
	c := New(1024, 0)
	entry := &Entry{Namespace: "default", Path: "a", Bytes: 200,
		Fingerprint: fsstore.Fingerprint{MtimeNS: 1, Size: 2}}
	c.Put("a", entry)
	got, ok := c.Get("a")
	if !ok || got != entry {
		t.Fatalf("expected hit, got=%v ok=%v", got, ok)
	}
}

func TestCacheLRUEviction(t *testing.T) {
	c := New(300, 0)
	c.Put("a", &Entry{Bytes: 100})
	c.Put("b", &Entry{Bytes: 100})
	c.Put("c", &Entry{Bytes: 100})
	c.Get("a")
	c.Put("d", &Entry{Bytes: 100})
	if _, ok := c.Get("b"); ok {
		t.Fatalf("expected 'b' to be evicted as LRU")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatalf("expected 'a' to remain (was just touched)")
	}
}

func TestCacheInvalidate(t *testing.T) {
	c := New(1024, 0)
	c.Put("k", &Entry{Bytes: 10})
	c.Invalidate("k")
	if _, ok := c.Get("k"); ok {
		t.Fatalf("expected miss after invalidate")
	}
}

func TestCacheTooLargeSkipped(t *testing.T) {
	c := New(100, 0)
	c.Put("k", &Entry{Bytes: 200})
	if _, ok := c.Get("k"); ok {
		t.Fatalf("entry larger than budget should not be cached")
	}
}
