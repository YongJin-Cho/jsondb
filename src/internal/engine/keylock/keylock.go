// Package keylock provides per-document-key locking and single-flight for loads.
//
// Reference: arch/adr-015-thread-safety-and-concurrency-model.md
package keylock

import "sync"

// KeyLock serializes access to (namespace, path) keys across goroutines.
//
// Implementation: a map of *entry guarded by a single mutex. Each entry has a
// reference count so finished waiters can release memory. This trades a small
// amount of contention on the global mutex for predictable memory usage; if
// the global mutex becomes a hotspot, swap in a sharded variant transparently.
type KeyLock struct {
	mu      sync.Mutex
	entries map[string]*entry
}

type entry struct {
	mu       sync.Mutex
	refCount int
}

// New returns an empty KeyLock.
func New() *KeyLock {
	return &KeyLock{entries: map[string]*entry{}}
}

// Acquire takes the exclusive lock for `key` and returns a release function.
// The release MUST be called exactly once.
func (k *KeyLock) Acquire(key string) func() {
	k.mu.Lock()
	e, ok := k.entries[key]
	if !ok {
		e = &entry{}
		k.entries[key] = e
	}
	e.refCount++
	k.mu.Unlock()

	e.mu.Lock()

	return func() {
		e.mu.Unlock()
		k.mu.Lock()
		e.refCount--
		if e.refCount == 0 {
			delete(k.entries, key)
		}
		k.mu.Unlock()
	}
}

// SingleFlight collapses concurrent calls with the same key into one execution.
//
// The first caller runs `fn`; subsequent callers block until it completes and
// receive the same (value, error). Used for read paths to avoid duplicate disk
// reads + parses on identical keys (ADR-015).
type SingleFlight struct {
	mu    sync.Mutex
	calls map[string]*sfCall
}

type sfCall struct {
	wg    sync.WaitGroup
	value any
	err   error
}

// NewSingleFlight returns an empty SingleFlight.
func NewSingleFlight() *SingleFlight {
	return &SingleFlight{calls: map[string]*sfCall{}}
}

// Do runs `fn` for `key`, deduplicating concurrent calls. The third return
// reports whether this caller's request was shared with an in-flight one.
func (s *SingleFlight) Do(key string, fn func() (any, error)) (any, error, bool) {
	s.mu.Lock()
	if c, ok := s.calls[key]; ok {
		s.mu.Unlock()
		c.wg.Wait()
		return c.value, c.err, true
	}
	c := &sfCall{}
	c.wg.Add(1)
	s.calls[key] = c
	s.mu.Unlock()

	c.value, c.err = fn()
	c.wg.Done()

	s.mu.Lock()
	delete(s.calls, key)
	s.mu.Unlock()

	return c.value, c.err, false
}
