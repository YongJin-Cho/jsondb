// Package cache implements raw/parsed caching and invalidation policy.
//
// References:
//   - arch/adr-007-cache-policy-raw-and-parsed.md
//   - arch/adr-008-cache-consistency-write-strategies.md
package cache

import (
	"container/list"
	"sync"
	"sync/atomic"

	"jsondb/internal/engine/fsstore"
)

// Entry is a cached document.
//
// Per ADR-007 the canonical cache form is parsed JSON; raw bytes are an
// optional secondary copy. `Bytes` is the conservative size estimate used by
// the LRU budget.
type Entry struct {
	Namespace   string
	Path        string
	Rev         string
	Fingerprint fsstore.Fingerprint
	Raw         []byte
	Parsed      map[string]any
	Bytes       int
}

// Cache is a thread-safe LRU keyed by (namespace, path) with a byte budget.
//
// Methods are safe for concurrent use. Internally the LRU bookkeeping holds
// only a single mutex and never touches disk while holding it.
type Cache struct {
	mu        sync.Mutex
	entries   map[string]*list.Element
	order     *list.List
	maxBytes  int64
	maxItems  int
	usedBytes int64

	hits          atomic.Uint64
	misses        atomic.Uint64
	invalidations atomic.Uint64
}

type listValue struct {
	key   string
	entry *Entry
}

// New returns a cache with the supplied byte budget. `maxItems` <= 0 means
// "no per-item cap" (only the byte budget applies).
func New(maxBytes int64, maxItems int) *Cache {
	if maxBytes < 0 {
		maxBytes = 0
	}
	return &Cache{
		entries:  map[string]*list.Element{},
		order:    list.New(),
		maxBytes: maxBytes,
		maxItems: maxItems,
	}
}

// Get looks up the entry for the key and marks it most-recently-used.
func (c *Cache) Get(key string) (*Entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*listValue).entry, true
}

// Put inserts or replaces an entry. Existing entries with the same key are
// evicted before the new one is admitted (so LRU ordering reflects the new
// write).
func (c *Cache) Put(key string, entry *Entry) {
	if c.maxBytes == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.entries[key]; ok {
		c.removeElement(old)
	}
	if int64(entry.Bytes) > c.maxBytes {
		// Single entry exceeds the budget; do not cache.
		return
	}
	el := c.order.PushFront(&listValue{key: key, entry: entry})
	c.entries[key] = el
	c.usedBytes += int64(entry.Bytes)
	c.evictIfNeeded()
}

// Invalidate drops the entry for the key, if any.
func (c *Cache) Invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.removeElement(el)
		c.invalidations.Add(1)
	}
}

// Stats returns a snapshot of current usage.
func (c *Cache) Stats() (entries int, bytes int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries), c.usedBytes
}

// RecordHit increments the cache-hit counter (fingerprint-stable read).
func (c *Cache) RecordHit() { c.hits.Add(1) }

// RecordMiss increments the counter when a document is loaded from disk.
func (c *Cache) RecordMiss() { c.misses.Add(1) }

// HitCount reports cache hits observed since startup.
func (c *Cache) HitCount() uint64 { return c.hits.Load() }

// MissCount reports cache misses (disk reads) observed since startup.
func (c *Cache) MissCount() uint64 { return c.misses.Load() }

// InvalidationCount reports explicit invalidations (delete, fingerprint mismatch, etc.).
func (c *Cache) InvalidationCount() uint64 { return c.invalidations.Load() }

func (c *Cache) evictIfNeeded() {
	for c.usedBytes > c.maxBytes || (c.maxItems > 0 && len(c.entries) > c.maxItems) {
		el := c.order.Back()
		if el == nil {
			return
		}
		c.removeElement(el)
	}
}

func (c *Cache) removeElement(el *list.Element) {
	v := el.Value.(*listValue)
	c.order.Remove(el)
	delete(c.entries, v.key)
	c.usedBytes -= int64(v.entry.Bytes)
	if c.usedBytes < 0 {
		c.usedBytes = 0
	}
}

// Key returns the canonical cache key for a (namespace, path) pair.
func Key(namespace, path string) string {
	return namespace + "\x00" + path
}
