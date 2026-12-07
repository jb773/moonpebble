package main

import (
	"sync"
	"time"
)

// swrCache is "show what we computed last, check in the background" for one kind of answer.
//
//   - History unchanged and the answer younger than fresh: served as is.
//   - History unchanged but older: served right away, marked stale, and recomputed in the background.
//   - History changed (import, edit, review, place): never served; the caller waits for new numbers,
//     so an edit is never followed by a page that ignores it. A computation that began before the change
//     does not count either: the caller waits for one that began after it.
//
// One computation per key and history generation runs at a time, however many callers ask. When the cache
// is full the entries used longest ago make room (not the whole map at once).
type swrCache[T any] struct {
	mu    sync.Mutex
	m     map[string]*swrEntry[T]
	busy  map[string]*swrRun[T]
	fresh time.Duration
	max   int
	clock uint64 // counts uses, for "used longest ago" (wall clock ticks are too coarse to order them)
}

type swrEntry[T any] struct {
	v    T
	gen  int64
	at   time.Time // when it was computed
	used uint64    // c.clock when it was last asked for
}

type swrRun[T any] struct {
	gen  int64 // the history generation it started under
	done chan struct{}
	v    T
}

func newSWR[T any](fresh time.Duration, max int) *swrCache[T] {
	return &swrCache[T]{m: map[string]*swrEntry[T]{}, busy: map[string]*swrRun[T]{}, fresh: fresh, max: max}
}

// start begins a computation unless one that started under gen (or later) is running; the caller holds c.mu.
func (c *swrCache[T]) start(key string, gen int64, compute func() T) *swrRun[T] {
	if run := c.busy[key]; run != nil && run.gen >= gen {
		return run
	}
	run := &swrRun[T]{gen: gen, done: make(chan struct{})}
	c.busy[key] = run
	go func() {
		defer close(run.done)
		v := compute()
		run.v = v
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.busy[key] == run {
			delete(c.busy, key)
		}
		// A slower run that began before a newer one never overwrites the newer answer.
		if e, ok := c.m[key]; ok && e.gen > run.gen {
			return
		}
		if _, ok := c.m[key]; !ok && len(c.m) >= c.max {
			c.evict()
		}
		c.clock++
		c.m[key] = &swrEntry[T]{v: v, gen: run.gen, at: time.Now(), used: c.clock}
	}()
	return run
}

// evict drops the entries asked for longest ago, about a tenth of the cache; the caller holds c.mu.
func (c *swrCache[T]) evict() {
	for n := max(1, c.max/10); n > 0 && len(c.m) > 0; n-- {
		var oldK string
		var oldT uint64
		for k, e := range c.m {
			if oldK == "" || e.used < oldT {
				oldK, oldT = k, e.used
			}
		}
		delete(c.m, oldK)
	}
}

// get returns the answer and whether it is the last one while a newer is being worked out.
func (c *swrCache[T]) get(key string, compute func() T) (T, bool) {
	gen := historyGen.Load() // taken first: a change while computing leaves the entry behind it
	c.mu.Lock()
	if e, ok := c.m[key]; ok && e.gen == gen {
		c.clock++
		e.used = c.clock
		stale := time.Since(e.at) >= c.fresh
		if stale {
			c.start(key, gen, compute)
		}
		c.mu.Unlock()
		return e.v, stale
	}
	run := c.start(key, gen, compute)
	c.mu.Unlock()
	<-run.done
	return run.v, false
}

// peek returns the last answer for key, if there is one, without computing anything (it may be stale).
func (c *swrCache[T]) peek(key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok {
		return e.v, true
	}
	var zero T
	return zero, false
}

// flightGroup runs one computation per key at a time; callers that ask meanwhile share its answer.
type flightGroup[T any] struct {
	mu   sync.Mutex
	busy map[string]*swrRun[T]
}

func (g *flightGroup[T]) do(key string, fn func() T) T {
	g.mu.Lock()
	if g.busy == nil {
		g.busy = map[string]*swrRun[T]{}
	}
	if run := g.busy[key]; run != nil {
		g.mu.Unlock()
		<-run.done
		return run.v
	}
	run := &swrRun[T]{done: make(chan struct{})}
	g.busy[key] = run
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.busy, key)
		g.mu.Unlock()
		close(run.done)
	}()
	run.v = fn()
	return run.v
}
