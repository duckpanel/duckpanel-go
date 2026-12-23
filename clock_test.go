package duckpanel

import (
	"sync"
	"time"
)

type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters map[chan time.Time]time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Unix(1700000000, 0), waiters: make(map[chan time.Time]time.Time)}
}

func (clk *fakeClock) option() Option {
	return option(func(c *config) { c.now = clk.Now; c.after = clk.After })
}

func (clk *fakeClock) Now() time.Time {
	clk.mu.Lock()
	defer clk.mu.Unlock()
	return clk.now
}

func (clk *fakeClock) After(d time.Duration) (<-chan time.Time, func() bool) {
	clk.mu.Lock()
	defer clk.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- clk.now
	} else {
		clk.waiters[ch] = clk.now.Add(d)
	}
	return ch, func() bool {
		clk.mu.Lock()
		defer clk.mu.Unlock()
		_, ok := clk.waiters[ch]
		delete(clk.waiters, ch)
		return ok
	}
}

func (clk *fakeClock) Advance(d time.Duration) {
	clk.mu.Lock()
	defer clk.mu.Unlock()
	clk.now = clk.now.Add(d)
	for ch, due := range clk.waiters {
		if !due.After(clk.now) {
			ch <- clk.now
			delete(clk.waiters, ch)
		}
	}
}
