package poller

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/rknightion/rss2torznab/internal/adapter"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/telemetry"
	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

// Doer is the part of the tracker client the poller uses.
type Doer interface {
	Do(ctx context.Context, p tracker.Purpose, url string, maxWait time.Duration, accept func([]byte) error) (tracker.Response, error)
}

// startEstimator is an optional extra on a Doer: when a request made now would leave the gate. The
// poller uses it to make its write-ahead state conservative while a request queues.
type startEstimator interface {
	ExpectedStart() time.Time
}

// Store is the part of the store the poller uses.
type Store interface {
	FeedState(ctx context.Context, feed string) (store.FeedState, error)
	SaveFeedState(ctx context.Context, st store.FeedState) error
	UpsertFeedItems(ctx context.Context, rs []model.Release, keys store.KeysFunc) (store.UpsertStats, error)
	AddGap(ctx context.Context, g store.Gap) error
}

// Config is everything one feed's poller needs.
type Config struct {
	Feed         adapter.FeedConfig
	Adapter      adapter.Adapter
	Client       Doer
	Store        Store
	Clock        ratelimit.Clock
	Keys         store.KeysFunc
	Enrich       func(model.Release) model.Release
	Categories   map[string]int
	BlockedUntil func() time.Time
	Offset       time.Duration
	Rand         func() float64
}

// Timing rules.
const (
	// MinInterval is the floor between two requests to one feed, through restarts and failures.
	MinInterval = config.MinFeedInterval
	// StartDelayMin and StartDelayMax bound the random delay after process start.
	StartDelayMin = 2 * time.Minute
	StartDelayMax = 10 * time.Minute
	// ShutdownGrace is how long an in-flight poll may run after the context is cancelled.
	ShutdownGrace = 10 * time.Second
)

// Poller polls one feed. Run is its only entry point; one Poller must not run twice at once.
type Poller struct {
	cfg  Config
	clk  ratelimit.Clock
	rnd  func() float64
	ttl  time.Duration // channel ttl from the last good reply
	log  *slog.Logger
	mu   sync.Mutex // guards lastSuccess, read by the metrics callback
	last time.Time  // lastSuccess

	tracer    trace.Tracer
	polls     metric.Int64Counter
	items     metric.Int64Counter
	gaps      metric.Int64Counter
	windowHrs metric.Float64Gauge
	collector *telemetry.Collector
	began     time.Time // start of the poll in progress, for its duration
}

// New builds a poller. Instruments come from the global meter provider, a no-op until serve
// installs one.
func New(cfg Config) *Poller {
	p := &Poller{cfg: cfg, clk: cfg.Clock, rnd: cfg.Rand, log: slog.Default()}
	if p.clk == nil {
		p.clk = ratelimit.SystemClock{}
	}
	if p.rnd == nil {
		p.rnd = rand.Float64 // #nosec G404 -- schedule jitter, not security
	}
	m := otel.Meter("github.com/rknightion/rss2torznab/internal/poller")
	p.tracer = otel.Tracer("github.com/rknightion/rss2torznab/internal/poller")
	// Instrument creation only fails on an invalid name, which these are not.
	p.polls, _ = m.Int64Counter(semconv.PollsName, metric.WithUnit(semconv.PollsUnit), metric.WithDescription(semconv.PollsDescription))
	p.items, _ = m.Int64Counter(semconv.ItemsName, metric.WithUnit(semconv.ItemsUnit), metric.WithDescription(semconv.ItemsDescription))
	p.gaps, _ = m.Int64Counter(semconv.GapsName, metric.WithUnit(semconv.GapsUnit), metric.WithDescription(semconv.GapsDescription))
	p.windowHrs, _ = m.Float64Gauge(semconv.FeedWindowName, metric.WithUnit(semconv.FeedWindowUnit), metric.WithDescription(semconv.FeedWindowDescription))
	p.collector = telemetry.NewCollector(cfg.Feed.Name)
	return p
}

func (p *Poller) feedAttr() attribute.KeyValue {
	return semconv.IoM7kniExporterCollectorNameKey.String(p.cfg.Feed.Name)
}

// counted records how a poll ended: on the polls counter, as one collection and on the poll's span.
func (p *Poller) counted(ctx context.Context, result attribute.KeyValue) {
	p.polls.Add(ctx, 1, metric.WithAttributes(p.feedAttr(), result))
	errorType := ""
	if result != semconv.PollResultOk {
		errorType = result.Value.AsString()
	}
	p.collector.Done(ctx, p.clk.Now().Sub(p.began), errorType)
	span := trace.SpanFromContext(ctx)
	span.SetAttributes(result)
	if result != semconv.PollResultOk {
		span.SetStatus(codes.Error, result.Value.AsString())
	}
}

// interval is max(configured interval, channel ttl, 30 minutes).
func (p *Poller) interval() time.Duration {
	return max(p.cfg.Feed.Interval, p.ttl, MinInterval)
}

// nextInterval draws the gap to the next poll: the interval plus or minus the jitter, never under
// 30 minutes.
func (p *Poller) nextInterval() time.Duration {
	j := time.Duration((2*p.rnd() - 1) * float64(p.cfg.Feed.Jitter))
	return max(p.interval()+j, MinInterval)
}

// startDelay is the random delay after process start, in [2, 10] minutes.
func (p *Poller) startDelay() time.Duration {
	return StartDelayMin + time.Duration(p.rnd()*float64(StartDelayMax-StartDelayMin))
}

// firstStart is the latest of next_poll_at, last_attempt_at + 30 min and now + random(2..10 min)
// plus the feed's offset.
func (p *Poller) firstStart(st store.FeedState, now time.Time) time.Time {
	start := now.Add(p.startDelay() + p.cfg.Offset)
	return laterOf(start, st.NextPollAt, st.LastAttemptAt.Add(MinInterval))
}

// nextStart is the start after a poll: the later of next_poll_at and last_attempt_at + 30 min.
func nextStart(st store.FeedState) time.Time {
	return laterOf(st.NextPollAt, st.LastAttemptAt.Add(MinInterval))
}

func laterOf(ts ...time.Time) time.Time {
	var out time.Time
	for _, t := range ts {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func (p *Poller) setLastSuccess(t time.Time) {
	p.mu.Lock()
	p.last = t
	p.mu.Unlock()
}

func (p *Poller) lastSuccess() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last
}

// Run polls until ctx is done and returns nil, or until the tracker rejects the credentials and it
// returns *tracker.ErrAuthFailed (the gate stays latched until the config changes and the process
// restarts). A poll in flight when ctx is cancelled has ShutdownGrace to finish.
func (p *Poller) Run(ctx context.Context) error {
	sctx := context.WithoutCancel(ctx) // state writes must survive shutdown
	st, err := p.cfg.Store.FeedState(sctx, p.cfg.Feed.Name)
	if err != nil {
		return err
	}
	p.setLastSuccess(st.LastSuccessAt)
	defer p.collector.ReportLastSuccess(p.lastSuccess)()

	now := p.clk.Now()
	if limit := now.Add(adapter.MaxFeedTTL); st.NextPollAt.After(limit) {
		// Save the limit so another restart cannot move it further away.
		st.NextPollAt = limit
		if err := p.cfg.Store.SaveFeedState(sctx, st); err != nil {
			return err
		}
	}
	start := p.firstStart(st, now)
	for {
		if d := start.Sub(p.clk.Now()); d > 0 {
			select {
			case <-p.clk.After(d):
			case <-ctx.Done():
				return nil
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		var authErr error
		st, authErr = p.poll(ctx, st)
		if authErr != nil {
			return authErr
		}
		start = nextStart(st)
	}
}

// requestContext lets a request outlive a cancelled parent by ShutdownGrace.
func (p *Poller) requestContext(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	stop := context.AfterFunc(parent, func() {
		select {
		case <-p.clk.After(ShutdownGrace):
			cancel()
		case <-ctx.Done():
		}
	})
	return ctx, func() { stop(); cancel() }
}

// poll makes one attempt and returns the updated state. Its error is non-nil only for a rejected
// credential; every other failure is recorded in the state and scheduled.
func (p *Poller) poll(ctx context.Context, st store.FeedState) (store.FeedState, error) {
	ctx, span := p.tracer.Start(ctx, semconv.FeedPollSpan, trace.WithNewRoot(), trace.WithAttributes(p.feedAttr()))
	defer span.End()
	p.began = p.clk.Now()
	sctx := context.WithoutCancel(ctx)
	feed := p.cfg.Feed.Name
	now := p.clk.Now()

	// Write-ahead: the attempt and the next poll time are committed before the request is sent,
	// so a crash during the request or the reply cannot cause an early re-poll. While the request
	// queues in the gate it cannot leave before the gate's expected start, so the attempt is
	// stamped no earlier than that.
	attempt := now
	if se, ok := p.cfg.Client.(startEstimator); ok {
		attempt = laterOf(now, se.ExpectedStart())
	}
	st.LastAttemptAt = attempt
	st.NextPollAt = attempt.Add(p.nextInterval())
	st.LastStatus = "attempting"
	if err := p.cfg.Store.SaveFeedState(sctx, st); err != nil {
		p.log.ErrorContext(sctx, "feed state not saved; skipping the poll", "feed", feed, "err", err)
		p.counted(sctx, semconv.PollResultStoreError)
		st.NextPollAt = now.Add(MinInterval)
		return st, nil
	}

	var parsed struct {
		meta  adapter.FeedMeta
		items []adapter.Item
	}
	accept := func(body []byte) error {
		var err error
		parsed.meta, parsed.items, err = p.cfg.Adapter.ParseFeed(body)
		return err
	}
	rctx, done := p.requestContext(ctx)
	resp, err := p.cfg.Client.Do(rctx, tracker.PurposePoll, p.cfg.Adapter.FeedURL(p.cfg.Feed), 0, accept)
	done()

	var blocked *tracker.ErrBlocked
	var authFailed *tracker.ErrAuthFailed
	switch {
	case errors.As(err, &authFailed):
		return p.authFailed(sctx, st, err)
	case errors.As(err, &blocked):
		return p.fail(sctx, st, "blocked", blocked.Until), nil
	case err != nil:
		var tooLong *tracker.ErrWaitTooLong
		if !errors.As(err, &tooLong) {
			p.completed(&st)
		}
		if ctx.Err() != nil {
			p.save(sctx, st)
			return st, nil // shutdown cut the request short; the floor runs from now
		}
		return p.fail(sctx, st, "error", time.Time{}), nil
	}
	p.completed(&st) // a reply came back, so a request was sent
	switch resp.Class {
	case tracker.ClassOK:
		return p.succeed(sctx, st, parsed.meta, parsed.items), nil
	case tracker.ClassAuthFailed:
		return p.authFailed(sctx, st, &tracker.ErrAuthFailed{})
	default:
		var until time.Time
		if p.cfg.BlockedUntil != nil {
			until = p.cfg.BlockedUntil()
		}
		return p.fail(sctx, st, resp.Class.String(), until), nil
	}
}

// completed moves the attempt to the time the request finished and schedules the next poll from
// it, so the floor between two requests runs from the actual request, not from before the gate
// queue. It never moves either time earlier. Call it only when a request may have been sent.
func (p *Poller) completed(st *store.FeedState) {
	end := p.clk.Now()
	if !end.After(st.LastAttemptAt) {
		return
	}
	st.LastAttemptAt = end
	st.NextPollAt = laterOf(st.NextPollAt, end.Add(p.nextInterval()))
}

func (p *Poller) authFailed(ctx context.Context, st store.FeedState, err error) (store.FeedState, error) {
	st.LastStatus = "auth_failed"
	p.save(ctx, st)
	p.counted(ctx, semconv.PollResultAuthFailed)
	return st, err
}

// fail records a failed attempt. The next poll is at the later of blockedUntil and
// last_attempt + max(30 min, the backoff for this feed's n-th consecutive failure).
func (p *Poller) fail(ctx context.Context, st store.FeedState, status string, blockedUntil time.Time) store.FeedState {
	st.Failures++
	st.LastStatus = status
	delay := max(MinInterval, ratelimit.Backoff(st.Failures, p.rnd))
	st.NextPollAt = laterOf(st.LastAttemptAt.Add(delay), blockedUntil)
	p.save(ctx, st)
	p.counted(ctx, semconv.PollResultKey.String(status))
	p.log.WarnContext(ctx, "feed poll failed", "feed", p.cfg.Feed.Name, "result", status, "failures", st.Failures, "next_poll_at", st.NextPollAt)
	return st
}

func (p *Poller) save(ctx context.Context, st store.FeedState) {
	if err := p.cfg.Store.SaveFeedState(ctx, st); err != nil {
		p.log.ErrorContext(ctx, "feed state not saved", "feed", p.cfg.Feed.Name, "err", err)
		p.collector.Error(ctx, semconv.PollResultStoreError.Value.AsString())
	}
}

// succeed stores a good reply, checks for a gap and records the window.
func (p *Poller) succeed(ctx context.Context, st store.FeedState, meta adapter.FeedMeta, items []adapter.Item) store.FeedState {
	feed := p.cfg.Feed.Name
	now := p.clk.Now()
	rs := make([]model.Release, 0, len(items))
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		r := adapter.ToRelease(it, feed, p.cfg.Categories, now)
		if p.cfg.Enrich != nil {
			r = p.cfg.Enrich(r)
		}
		rs = append(rs, r)
		ids = append(ids, it.TorrentID)
	}
	stats, err := p.cfg.Store.UpsertFeedItems(ctx, rs, p.cfg.Keys)
	if err != nil {
		p.log.ErrorContext(ctx, "feed items not stored", "feed", feed, "err", err)
		return p.fail(ctx, st, "store_error", time.Time{})
	}

	if gap, ok := detectGap(st, meta, ids); ok {
		gap.Feed, gap.DetectedAt = feed, now
		if err := p.cfg.Store.AddGap(ctx, gap); err != nil {
			p.log.ErrorContext(ctx, "gap not stored", "feed", feed, "err", err)
			p.collector.Error(ctx, semconv.PollResultStoreError.Value.AsString())
		}
		p.gaps.Add(ctx, 1, metric.WithAttributes(p.feedAttr()))
		p.log.WarnContext(ctx, "possible gap: this poll shares no item with the previous one",
			"feed", feed, "from_id", gap.FromID, "to_id", gap.ToID)
	}
	hours := windowHours(items)
	p.windowHrs.Record(ctx, hours, metric.WithAttributes(p.feedAttr()))

	if meta.TTL > 0 {
		p.ttl = meta.TTL
		st.NextPollAt = laterOf(st.NextPollAt, st.LastAttemptAt.Add(meta.TTL))
	}
	for _, o := range []struct {
		name string
		n    int
	}{{"new", stats.New}, {"seen", stats.Seen}, {"renamed", stats.Renamed}, {"merged", stats.Merged}, {"filled", stats.Filled}, {"duplicate", stats.Duplicate}} {
		if o.n > 0 {
			p.items.Add(ctx, int64(o.n), metric.WithAttributes(p.feedAttr(), semconv.FeedItemOutcomeKey.String(o.name)))
		}
	}
	p.counted(ctx, semconv.PollResultOk)
	trace.SpanFromContext(ctx).SetAttributes(semconv.FeedItemsKey.Int(len(items)), semconv.FeedNewItemsKey.Int(stats.New))

	st.LastSuccessAt, st.LastStatus, st.Failures = now, "ok", 0
	if len(ids) > 0 {
		st.LastIDs = ids
	}
	for _, id := range ids {
		st.MaxTorrentID = max(st.MaxTorrentID, id)
	}
	p.save(ctx, st)
	p.setLastSuccess(now)
	p.log.InfoContext(ctx, "feed polled", "feed", feed, "items", len(items), "new", stats.New, "window_hours", hours)
	return st
}

// detectGap applies the overlap rule. There must be a previous successful poll, the reply must
// hold the full window, and none of its ids may appear among the previous poll's ids. The likely
// range runs from the previous poll's newest id to this poll's oldest.
func detectGap(prev store.FeedState, meta adapter.FeedMeta, ids []int64) (store.Gap, bool) {
	if prev.LastSuccessAt.IsZero() || len(prev.LastIDs) == 0 || len(ids) == 0 {
		return store.Gap{}, false
	}
	if meta.Window == 0 || meta.Items < meta.Window {
		return store.Gap{}, false
	}
	for _, id := range ids {
		if slices.Contains(prev.LastIDs, id) {
			return store.Gap{}, false
		}
	}
	return store.Gap{FromID: slices.Max(prev.LastIDs), ToID: slices.Min(ids)}, true
}

// windowHours is the time span of one reply's items, newest to oldest.
func windowHours(items []adapter.Item) float64 {
	if len(items) < 2 {
		return 0
	}
	lo, hi := items[0].PublishedAt, items[0].PublishedAt
	for _, it := range items {
		if it.PublishedAt.Before(lo) {
			lo = it.PublishedAt
		}
		if it.PublishedAt.After(hi) {
			hi = it.PublishedAt
		}
	}
	return hi.Sub(lo).Hours()
}
