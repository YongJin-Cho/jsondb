package keylock

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeyLockSerializesSameKey(t *testing.T) {
	k := New()
	var inFlight atomic.Int32
	var maxObserved atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release := k.Acquire("doc")
			defer release()
			n := inFlight.Add(1)
			if n > maxObserved.Load() {
				maxObserved.Store(n)
			}
			time.Sleep(2 * time.Millisecond)
			inFlight.Add(-1)
		}()
	}
	wg.Wait()
	if maxObserved.Load() != 1 {
		t.Fatalf("expected only one holder at a time, observed max=%d", maxObserved.Load())
	}
}

func TestKeyLockIndependentKeys(t *testing.T) {
	k := New()
	r1 := k.Acquire("a")
	defer r1()
	done := make(chan struct{})
	go func() {
		r2 := k.Acquire("b")
		r2()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("independent key was blocked")
	}
}

func TestSingleFlight(t *testing.T) {
	sf := NewSingleFlight()
	var calls atomic.Int32
	results := make(chan any, 5)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, _, _ := sf.Do("k", func() (any, error) {
				calls.Add(1)
				time.Sleep(10 * time.Millisecond)
				return "shared", nil
			})
			results <- v
		}()
	}
	wg.Wait()
	close(results)
	if calls.Load() != 1 {
		t.Fatalf("expected single fn execution, got %d", calls.Load())
	}
	for v := range results {
		if v != "shared" {
			t.Fatalf("unexpected result: %v", v)
		}
	}
}
