// Package testutil holds fakes shared by tests in several packages.
package testutil

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/ratelimit"
)

// FakeClock is a manually advanced ratelimit.Clock.
type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	at time.Time
	ch chan time.Time
}

// NewFakeClock returns a clock standing at start.
func NewFakeClock(start time.Time) *FakeClock { return &FakeClock{now: start} }

// Now returns the fake time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// After returns a channel that fires once the clock has advanced by d.
func (c *FakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.timers = append(c.timers, fakeTimer{at: c.now.Add(d), ch: ch})
	return ch
}

// Advance moves the clock forward by d and fires every timer that is due.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	kept := c.timers[:0]
	for _, t := range c.timers {
		if !t.at.After(c.now) {
			t.ch <- c.now
			continue
		}
		kept = append(kept, t)
	}
	c.timers = kept
}

// Waiters reports how many timers are pending.
func (c *FakeClock) Waiters() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// WaitForWaiters blocks until n timers are pending, failing the test after twenty seconds.
func (c *FakeClock) WaitForWaiters(t testing.TB, n int) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for c.Waiters() < n {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d timers, have %d", n, c.Waiters())
		}
		time.Sleep(time.Millisecond)
	}
}

// MemGateStore is an in-memory ratelimit.StateStore.
type MemGateStore struct {
	mu    sync.Mutex
	state ratelimit.GateState
	Saves int
}

// LoadGate returns the held state.
func (m *MemGateStore) LoadGate(context.Context) (ratelimit.GateState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, nil
}

// SaveGate keeps s.
func (m *MemGateStore) SaveGate(_ context.Context, s ratelimit.GateState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = s
	m.Saves++
	return nil
}

// State returns the held state.
func (m *MemGateStore) State() ratelimit.GateState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// Set replaces the held state.
func (m *MemGateStore) Set(s ratelimit.GateState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = s
}
