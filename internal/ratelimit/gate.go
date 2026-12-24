package ratelimit

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"
)

// Backoff constants. After the n-th consecutive blocking failure the gate blocks for d/2 plus a
// random value in (0, d/2], where d = BackoffBase * 2^(n-1), capped at BackoffCap.
const (
	BackoffBase = 30 * time.Minute
	BackoffCap  = 6 * time.Hour

	// DefaultRetryAfter blocks the gate after a 429 that names no Retry-After.
	DefaultRetryAfter = time.Hour
	// MinRetryAfter and MaxRetryAfter clamp a Retry-After the site sent: zero would mean an
	// immediate retry into a site that just pushed back, and a day or more is not credible.
	MinRetryAfter = time.Minute
	MaxRetryAfter = 24 * time.Hour
)

// BlockedError says the gate is blocked until a time.
type BlockedError struct {
	Until  time.Time
	Reason string
}

func (e *BlockedError) Error() string {
	return fmt.Sprintf("gate blocked until %s (%s)", e.Until.UTC().Format(time.RFC3339), e.Reason)
}

// WaitTooLongError says the queue wait would pass the caller's limit.
type WaitTooLongError struct{ ExpectedStart time.Time }

func (e *WaitTooLongError) Error() string {
	return fmt.Sprintf("gate queue wait too long; expected start %s", e.ExpectedStart.UTC().Format(time.RFC3339))
}

// AuthFailedError says the tracker rejected the credentials and the config has not changed since.
type AuthFailedError struct{}

func (e *AuthFailedError) Error() string { return "gate latched: credentials rejected" }

// Backoff returns the block length after the n-th consecutive blocking failure. rnd returns a
// value in [0, 1); the result lies in [d/2, d].
func Backoff(n int, rnd func() float64) time.Duration {
	d := BackoffBase
	for i := 1; i < n && d < BackoffCap; i++ {
		d *= 2
	}
	d = min(d, BackoffCap)
	half := d / 2
	return half + time.Duration(float64(half)*(1-rnd()))
}

// Gate spaces requests to the tracker, blocks them after push-back and persists both. Requests are
// served first come, first served, each starting at least the minimum gap after the previous start.
type Gate struct {
	clk         Clock
	store       StateStore
	minGap      time.Duration
	fingerprint string
	rnd         func() float64

	mu   sync.Mutex
	st   GateState
	tail time.Time // start time of the last reserved request
	// last is closed when the most recent reservation has finished acquiring or given up, so a
	// later waiter that wakes late still goes after it.
	last chan struct{}
}

// Option configures a Gate.
type Option func(*Gate)

// WithRand sets the randomness source for backoff jitter; it returns values in [0, 1).
func WithRand(f func() float64) Option { return func(g *Gate) { g.rnd = f } }

// New builds a Gate from persisted state. The auth-failed latch survives a restart only while the
// credentials fingerprint is unchanged.
func New(ctx context.Context, minGap time.Duration, clk Clock, store StateStore, fingerprint string, opts ...Option) (*Gate, error) {
	g := &Gate{clk: clk, store: store, minGap: minGap, fingerprint: fingerprint,
		rnd: rand.Float64} // #nosec G404 -- backoff jitter, not security
	for _, o := range opts {
		o(g)
	}
	st, err := store.LoadGate(ctx)
	if err != nil {
		return nil, fmt.Errorf("load gate state: %w", err)
	}
	if st.AuthFailed && st.AuthKeyFingerprint != fingerprint {
		st.AuthFailed, st.AuthKeyFingerprint = false, ""
		if err := store.SaveGate(ctx, st); err != nil {
			return nil, fmt.Errorf("clear auth latch: %w", err)
		}
	}
	g.st = st
	g.tail = st.LastRequestAt
	g.last = make(chan struct{})
	close(g.last)
	return g, nil
}

// refusal reports why a request cannot start now, or nil. The caller holds g.mu.
func (g *Gate) refusal(now time.Time) error {
	if g.st.AuthFailed {
		return &AuthFailedError{}
	}
	if now.Before(g.st.BlockedUntil) {
		return &BlockedError{Until: g.st.BlockedUntil, Reason: g.st.Reason}
	}
	return nil
}

// slot is when a request made at now would start. The caller holds g.mu.
func (g *Gate) slot(now time.Time) time.Time {
	start := now
	if !g.tail.IsZero() {
		if next := g.tail.Add(g.minGap); next.After(start) {
			start = next
		}
	}
	return start
}

// ExpectedStart is when a request made now would start, ignoring blocks.
func (g *Gate) ExpectedStart() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.slot(g.clk.Now())
}

// Acquire reserves the next slot and waits for it. It returns *BlockedError or *AuthFailedError
// when the gate refuses, *WaitTooLongError when maxWait is positive and the slot is further away
// than that (nothing is reserved), or the context's error. On success LastRequestAt has been
// persisted and the caller may send its request.
func (g *Gate) Acquire(ctx context.Context, maxWait time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.Lock()
	now := g.clk.Now()
	if err := g.refusal(now); err != nil {
		g.mu.Unlock()
		return err
	}
	start := g.slot(now)
	if maxWait > 0 && start.Sub(now) > maxWait {
		g.mu.Unlock()
		return &WaitTooLongError{ExpectedStart: start}
	}
	prev, prevDone := g.tail, g.last
	done := make(chan struct{})
	g.tail, g.last = start, done
	g.mu.Unlock()
	defer close(done)

	if d := start.Sub(now); d > 0 {
		select {
		case <-g.clk.After(d):
		case <-ctx.Done():
			g.giveBack(start, prev)
			return ctx.Err()
		}
	}
	// Waiters resumed late (a suspended host) can all be overdue at once: go in order, behind the
	// one ahead of us.
	select {
	case <-prevDone:
	case <-ctx.Done():
		g.giveBack(start, prev)
		return ctx.Err()
	}

	for {
		g.mu.Lock()
		if err := ctx.Err(); err != nil {
			g.giveBackLocked(start, prev)
			g.mu.Unlock()
			return err
		}
		now = g.clk.Now()
		if err := g.refusal(now); err != nil {
			g.mu.Unlock()
			return err // a block arrived while we queued
		}
		// Space from the request that was actually let through, not from the planned slot.
		if next := g.st.LastRequestAt.Add(g.minGap); !g.st.LastRequestAt.IsZero() && now.Before(next) {
			g.mu.Unlock()
			select {
			case <-g.clk.After(next.Sub(now)):
				continue
			case <-ctx.Done():
				g.mu.Lock()
				g.giveBackLocked(start, prev)
				g.mu.Unlock()
				return ctx.Err()
			}
		}
		defer g.mu.Unlock()
		g.st.LastRequestAt = now
		// Persist before releasing, so a crash cannot forget a request that may have been sent.
		if err := g.store.SaveGate(context.WithoutCancel(ctx), g.st); err != nil {
			return fmt.Errorf("persist request time: %w", err)
		}
		// The save can stall (the store has one writer), so the request leaves now, not at the
		// stamp that was persisted. The persisted stamp stays the earlier one, so a restart never
		// assumes a later send than the one recorded; the next send is spaced from the real
		// departure.
		if left := g.clk.Now(); left.After(g.st.LastRequestAt) {
			g.st.LastRequestAt = left
			if left.After(g.tail) {
				g.tail = left
			}
		}
		return nil
	}
}

func (g *Gate) giveBack(start, prev time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.giveBackLocked(start, prev)
}

// giveBackLocked frees a reserved slot when nobody queued behind it. The caller holds g.mu.
func (g *Gate) giveBackLocked(start, prev time.Time) {
	if g.tail.Equal(start) {
		g.tail = prev
	}
}

func (g *Gate) save(ctx context.Context) {
	if err := g.store.SaveGate(context.WithoutCancel(ctx), g.st); err != nil {
		slog.Default().Warn("gate state not saved", "err", err)
	}
}

// Success records an accepted reply: the failure count resets.
func (g *Gate) Success(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.st.Failures == 0 {
		return
	}
	g.st.Failures = 0
	if !g.clk.Now().Before(g.st.BlockedUntil) {
		g.st.Reason = ""
	}
	g.save(ctx)
}

func (g *Gate) block(ctx context.Context, d time.Duration, reason string) time.Time {
	until := g.clk.Now().Add(d)
	if until.After(g.st.BlockedUntil) {
		g.st.BlockedUntil, g.st.Reason = until, reason
	}
	g.save(ctx)
	return g.st.BlockedUntil
}

// Fail records a blocking failure (block page, challenge or other 4xx) and blocks every request
// with the backoff formula. It returns the time the gate is blocked until.
func (g *Gate) Fail(ctx context.Context, reason string) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.st.Failures++
	return g.block(ctx, Backoff(g.st.Failures, g.rnd), reason)
}

// RateLimited records a 429 and blocks every request for retryAfter (DefaultRetryAfter if zero,
// otherwise clamped to [MinRetryAfter, MaxRetryAfter]). It counts as a blocking failure.
func (g *Gate) RateLimited(ctx context.Context, retryAfter time.Duration) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.st.Failures++
	d := DefaultRetryAfter
	if retryAfter > 0 {
		d = min(max(retryAfter, MinRetryAfter), MaxRetryAfter)
	}
	return g.block(ctx, d, "rate_limited")
}

// AuthFail latches the gate: every request is refused until a gate is built with a different
// credentials fingerprint.
func (g *Gate) AuthFail(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.st.AuthFailed, g.st.AuthKeyFingerprint, g.st.Reason = true, g.fingerprint, "auth_failed"
	g.save(ctx)
}

// State returns a copy of the current state.
func (g *Gate) State() GateState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.st
}
