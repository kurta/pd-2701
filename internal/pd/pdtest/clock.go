package pdtest

import (
	"context"
	"sync"
	"time"
)

// Clock is a fake clock with a matching Sleep. Sleep records each requested
// wait, moves the clock forward by that amount, and returns at once, so tests
// of the retry deadline run instantly.
type Clock struct {
	mu      sync.Mutex
	now     time.Time
	waits   []time.Duration
	onSleep func()
}

// NewClock returns a clock set to a fixed time.
func NewClock() *Clock {
	return &Clock{now: time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)}
}

// Now returns the fake time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Sleep records d and advances the clock. If OnSleep was set, its function
// runs first (once), which is how tests simulate Ctrl-C during a wait.
func (c *Clock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
	f := c.onSleep
	c.onSleep = nil
	c.mu.Unlock()
	if f != nil {
		f()
	}
	return ctx.Err()
}

// Waits returns every wait requested so far.
func (c *Clock) Waits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waits...)
}

// OnSleep runs f inside the next call to Sleep.
func (c *Clock) OnSleep(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onSleep = f
}
