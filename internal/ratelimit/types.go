// Package ratelimit spaces and blocks requests to the tracker.
package ratelimit

import (
	"context"
	"time"
)

// Clock is the time source, injectable for tests.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// SystemClock is the real clock.
type SystemClock struct{}

// Now returns the current time.
func (SystemClock) Now() time.Time { return time.Now() }

// After waits for d.
func (SystemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// GateState is the persisted state of the gate.
type GateState struct {
	LastRequestAt      time.Time
	BlockedUntil       time.Time
	Failures           int
	Reason             string
	AuthFailed         bool
	AuthKeyFingerprint string // hex sha256 of base_url + "\n" + rss_key when AuthFailed was set
}

// StateStore persists the gate state.
type StateStore interface {
	LoadGate(ctx context.Context) (GateState, error)
	SaveGate(ctx context.Context, s GateState) error
}
