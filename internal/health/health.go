// Package health builds the /health report. It sends no requests and imports no HTTP code: the
// Torznab server serves the report and maps it to a status code.
package health

import (
	"context"
	"time"

	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/store"
)

// Pinger checks the store answers.
type Pinger interface {
	Ping(ctx context.Context) error
}

// FeedStates reads a feed's persisted poll state.
type FeedStates interface {
	FeedState(ctx context.Context, feed string) (store.FeedState, error)
}

// GateLoader reads the gate's persisted state.
type GateLoader interface {
	LoadGate(ctx context.Context) (ratelimit.GateState, error)
}

// Checker gathers the report. The store implements Pinger, FeedStates and GateLoader.
type Checker struct {
	Store     Pinger
	Feeds     FeedStates
	FeedNames []string
	Gate      GateLoader
	// CatalogueRefreshedAt returns when the catalogue was last refreshed (zero if never). Nil means the
	// catalogue is off.
	CatalogueRefreshedAt func(ctx context.Context) (time.Time, error)
	Now                  func() time.Time
}

// GateReport is the gate's state.
type GateReport struct {
	BlockedUntil *time.Time `json:"blocked_until"` // null unless blocked now
	Reason       string     `json:"reason"`
	AuthFailed   bool       `json:"auth_failed"`
	Error        string     `json:"error,omitempty"`
}

// Report is the /health body.
type Report struct {
	Store string `json:"store"` // "ok" or the error
	// Feeds maps each feed to the seconds since its last successful poll, or null if it has none.
	Feeds map[string]*float64 `json:"feeds"`
	Gate  GateReport          `json:"gate"`
	// Catalogue is the seconds since the last refresh, "never", or "off".
	Catalogue any `json:"catalogue"`
}

// Status is the HTTP status for the report: 503 only when the store does not answer, so a stale feed
// never restarts the container into an early poll.
func (r Report) Status() int {
	if r.Store != "ok" {
		return 503
	}
	return 200
}

// Check builds the report.
func (c *Checker) Check(ctx context.Context) Report {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	r := Report{Store: "ok", Feeds: map[string]*float64{}, Catalogue: "off"}
	if err := c.Store.Ping(ctx); err != nil {
		r.Store = err.Error()
		return r
	}
	for _, name := range c.FeedNames {
		r.Feeds[name] = nil
		if c.Feeds == nil {
			continue
		}
		st, err := c.Feeds.FeedState(ctx, name)
		if err != nil || st.LastSuccessAt.IsZero() {
			continue
		}
		age := now().Sub(st.LastSuccessAt).Seconds()
		r.Feeds[name] = &age
	}
	if c.Gate != nil {
		g, err := c.Gate.LoadGate(ctx)
		if err != nil {
			r.Gate.Error = err.Error()
		} else {
			r.Gate.Reason, r.Gate.AuthFailed = g.Reason, g.AuthFailed
			if g.BlockedUntil.After(now()) {
				u := g.BlockedUntil.UTC()
				r.Gate.BlockedUntil = &u
			}
		}
	}
	if c.CatalogueRefreshedAt != nil {
		at, err := c.CatalogueRefreshedAt(ctx)
		switch {
		case err != nil || at.IsZero():
			r.Catalogue = "never"
		default:
			r.Catalogue = now().Sub(at).Seconds()
		}
	}
	return r
}
