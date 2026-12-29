package poller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/adapter"
	"github.com/rknightion/rss2torznab/internal/adapter/unit3d"
	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/testutil"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

const half = 0.5 // the fixed random draw: jitter 0, start delay 6 min, backoff 0.75 d

// feedXML builds a feed holding the given torrent ids, newest first, one minute apart.
func feedXML(ids ...int64) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\"?><rss version=\"2.0\"><channel><title>t</title><ttl>120</ttl>")
	for i, id := range ids {
		fmt.Fprintf(&b, "<item><title>Show %d S01E01 [720p]</title><link>https://tracker.example.invalid/torrent/download/%d.K</link>"+
			"<description>Soaps / HD720p / 1.00 GiB</description><author>Uploaded By u</author><pubDate>%s</pubDate>"+
			"<comments>https://tracker.example.invalid/torrents/%d</comments></item>",
			id, id, t0.Add(-time.Duration(i)*time.Minute).Format(time.RFC1123Z), id)
	}
	b.WriteString("</channel></rss>")
	return b.String()
}

func idRange(from, to int64) []int64 { // descending, like a feed
	var ids []int64
	for id := to; id >= from; id-- {
		ids = append(ids, id)
	}
	return ids
}

type reply struct {
	body  string
	class tracker.Class
	err   error
	panic bool
}

// fakeDoer is a scripted tracker. Like the real client it runs accept on a 200 body.
type fakeDoer struct {
	clk     *testutil.FakeClock
	mu      sync.Mutex
	calls   []time.Time
	replies []reply // consumed in order; the last repeats
	block   func(ctx context.Context)
	// expected is what ExpectedStart reports, the gate's queue slot; zero means now.
	expected time.Time
}

// ExpectedStart stands in for the gate's expected start time.
func (f *fakeDoer) ExpectedStart() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.expected.IsZero() {
		return f.clk.Now()
	}
	return f.expected
}

func (f *fakeDoer) Do(ctx context.Context, p tracker.Purpose, url string, maxWait time.Duration, accept func([]byte) error) (tracker.Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, f.clk.Now())
	n := len(f.calls)
	r := f.replies[min(n, len(f.replies))-1]
	block := f.block
	f.mu.Unlock()
	if block != nil {
		block(ctx)
		if ctx.Err() != nil { // the real client gives up when its context ends
			return tracker.Response{}, ctx.Err()
		}
	}
	if r.panic {
		panic("crash mid-reply")
	}
	if r.err != nil {
		return tracker.Response{}, r.err
	}
	resp := tracker.Response{Status: 200, Body: []byte(r.body), Class: r.class}
	if r.class == tracker.ClassOK && accept != nil && accept(resp.Body) != nil {
		resp.Class = tracker.ClassBlockPage
	}
	return resp, nil
}

func (f *fakeDoer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type harness struct {
	t       *testing.T
	clk     *testutil.FakeClock
	store   *store.Store
	doer    *fakeDoer
	blocked time.Time
	cfg     Config
}

func newHarness(t *testing.T, st *store.Store, replies ...reply) *harness {
	t.Helper()
	h := &harness{t: t, clk: testutil.NewFakeClock(t0)}
	if st == nil {
		var err error
		st, err = store.Open(context.Background(), filepath.Join(t.TempDir(), "x.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
	}
	h.store = st
	h.doer = &fakeDoer{clk: h.clk, replies: replies}
	ad, err := unit3d.New(config.Site{BaseURL: "https://tracker.example.invalid", RSSKey: "K"})
	if err != nil {
		t.Fatal(err)
	}
	h.cfg = Config{
		Feed:    adapter.FeedConfig{Name: "latest", ID: 7, Interval: 2 * time.Hour, Jitter: 10 * time.Minute},
		Adapter: ad, Client: h.doer, Store: st, Clock: h.clk,
		Keys:         func(r model.Release) model.Keys { return model.Keys{NameFold: " " + strings.ToLower(r.RawTitle) + " "} },
		Categories:   map[string]int{"Soaps": 5},
		BlockedUntil: func() time.Time { return h.blocked },
		Rand:         func() float64 { return half },
	}
	return h
}

// run starts a poller and returns a stop function. A panic in the poller ends it, as a crash would,
// and is reported on the returned channel.
func (h *harness) run() (stop func(), crashed <-chan any) {
	ctx, cancel := context.WithCancel(context.Background())
	crash := make(chan any, 1)
	done := make(chan struct{})
	p := New(h.cfg)
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				crash <- r
			}
		}()
		_ = p.Run(ctx)
	}()
	return func() {
		cancel()
		h.clk.Advance(time.Minute) // release a pending sleep
		<-done
	}, crash
}

func (h *harness) waitCalls(n int) {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for h.doer.count() < n {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %d calls, have %d", n, h.doer.count())
		}
		time.Sleep(time.Millisecond)
	}
}

// waitIdle waits until the poller has finished a poll and is sleeping again.
func (h *harness) waitIdle() { h.t.Helper(); h.clk.WaitForWaiters(h.t, 1) }

func (h *harness) state() store.FeedState {
	h.t.Helper()
	st, err := h.store.FeedState(context.Background(), "latest")
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

func (h *harness) seed(st store.FeedState) {
	h.t.Helper()
	st.Feed = "latest"
	if err := h.store.SaveFeedState(context.Background(), st); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) rows() int {
	h.t.Helper()
	hits, err := h.store.Latest(context.Background(), store.Filter{}, 1000)
	if err != nil {
		h.t.Fatal(err)
	}
	return len(hits)
}

func TestStartRule(t *testing.T) {
	cases := []struct {
		name  string
		seed  store.FeedState
		off   time.Duration
		start time.Duration // from t0
	}{
		{"fresh store: now plus 6 minutes", store.FeedState{}, 0, 6 * time.Minute},
		{"fresh store with a feed offset", store.FeedState{}, time.Hour, 66 * time.Minute},
		{"persisted next_poll_at is later", store.FeedState{LastAttemptAt: t0.Add(-3 * time.Hour), NextPollAt: t0.Add(90 * time.Minute)}, 0, 90 * time.Minute},
		{"persisted delay is at most one day", store.FeedState{NextPollAt: t0.Add(365 * 24 * time.Hour)}, 0, 24 * time.Hour},
		{"last attempt plus 30 minutes is later", store.FeedState{LastAttemptAt: t0.Add(-5 * time.Minute), NextPollAt: t0.Add(-time.Hour)}, 0, 25 * time.Minute},
		{"overdue after an outage: now plus 6 minutes", store.FeedState{LastAttemptAt: t0.Add(-3 * time.Hour), NextPollAt: t0.Add(-time.Hour)}, 0, 6 * time.Minute},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, nil, reply{body: feedXML(1), class: tracker.ClassOK})
			h.cfg.Offset = c.off
			h.seed(c.seed)
			stop, _ := h.run()
			defer stop()
			h.waitIdle()
			h.clk.Advance(c.start - time.Second)
			time.Sleep(20 * time.Millisecond)
			if n := h.doer.count(); n != 0 {
				t.Fatalf("%d requests before the start time", n)
			}
			h.clk.Advance(time.Second)
			h.waitCalls(1)
			if got := h.doer.calls[0]; !got.Equal(t0.Add(c.start)) {
				t.Fatalf("first request at %s, want %s", got, t0.Add(c.start))
			}
		})
	}
}

func TestWriteAheadAndCrashMidReply(t *testing.T) {
	h := newHarness(t, nil, reply{panic: true})
	h.cfg.Feed.Interval, h.cfg.Feed.Jitter = config.MinFeedInterval, 0
	stop, crashed := h.run()
	defer stop()
	h.waitIdle()
	h.clk.Advance(6 * time.Minute)
	h.waitCalls(1)
	select {
	case <-crashed:
	case <-time.After(5 * time.Second):
		t.Fatal("the fake tracker did not crash the poller")
	}
	attempt := t0.Add(6 * time.Minute)
	st := h.state()
	if !st.LastAttemptAt.Equal(attempt) || st.NextPollAt.Before(attempt.Add(config.MinFeedInterval)) {
		t.Fatalf("write-ahead state after the crash: %+v", st)
	}
	if !st.LastSuccessAt.IsZero() {
		t.Fatal("a crashed poll must not look like a success")
	}

	// Restart five minutes later on the same store: no request before last_attempt + 30 min.
	h2 := newHarness(t, h.store, reply{body: feedXML(1), class: tracker.ClassOK})
	h2.clk.Advance(11 * time.Minute) // t0 + 11 min
	h2.cfg.Feed.Interval = config.MinFeedInterval
	h2.cfg.Feed.Jitter = 0
	stop2, _ := h2.run()
	defer stop2()
	h2.waitIdle()
	h2.clk.Advance(attempt.Add(config.MinFeedInterval).Sub(h2.clk.Now()) - time.Second)
	time.Sleep(20 * time.Millisecond)
	if n := h2.doer.count(); n != 0 {
		t.Fatalf("%d requests before last_attempt + 30 min", n)
	}
	h2.clk.Advance(time.Second)
	h2.waitCalls(1)
}

// A request that queued in the gate is followed by the next poll no sooner than its completion
// plus the floor, not the floor after the moment the poll was scheduled.
func TestQueuedRequestFloorRunsFromCompletion(t *testing.T) {
	const queued = 10 * time.Second
	h := newHarness(t, nil, reply{body: feedXML(1), class: tracker.ClassOK})
	h.cfg.Feed.Interval, h.cfg.Feed.Jitter = config.MinFeedInterval, 0
	h.doer.expected = t0.Add(6*time.Minute + queued)
	h.doer.block = func(ctx context.Context) {
		select {
		case <-h.clk.After(queued):
		case <-ctx.Done():
		}
	}
	stop, _ := h.run()
	defer stop()
	h.waitIdle()
	h.clk.Advance(6 * time.Minute)
	h.waitCalls(1)
	h.clk.WaitForWaiters(t, 1)
	h.clk.Advance(queued)
	h.waitCalls(1)
	h.waitIdle()
	done := t0.Add(6*time.Minute + queued)
	st := h.state()
	if want := done.Add(config.MinFeedInterval); st.NextPollAt.Before(want) {
		t.Fatalf("NextPollAt = %s, want no sooner than completion + 30 min = %s", st.NextPollAt, want)
	}
	if st.LastAttemptAt.Before(done) {
		t.Fatalf("LastAttemptAt = %s, want no sooner than completion %s", st.LastAttemptAt, done)
	}
}

// A crash while the request waits in the gate queue must leave a floor that runs from the
// earliest moment the request could have been sent.
func TestCrashDuringQueueWaitFloorRunsFromExpectedStart(t *testing.T) {
	const queued = 10 * time.Second
	h := newHarness(t, nil, reply{panic: true})
	h.cfg.Feed.Interval, h.cfg.Feed.Jitter = config.MinFeedInterval, 0
	expected := t0.Add(6*time.Minute + queued)
	h.doer.expected = expected
	stop, crashed := h.run()
	defer stop()
	h.waitIdle()
	h.clk.Advance(6 * time.Minute)
	h.waitCalls(1)
	select {
	case <-crashed:
	case <-time.After(5 * time.Second):
		t.Fatal("the fake tracker did not crash the poller")
	}
	st := h.state()
	if st.LastAttemptAt.Before(expected) || st.NextPollAt.Before(expected.Add(config.MinFeedInterval)) {
		t.Fatalf("write-ahead state %+v, want attempt >= %s and next poll >= %s", st, expected, expected.Add(config.MinFeedInterval))
	}

	h2 := newHarness(t, h.store, reply{body: feedXML(1), class: tracker.ClassOK})
	h2.clk.Advance(11 * time.Minute)
	h2.cfg.Feed.Interval, h2.cfg.Feed.Jitter = config.MinFeedInterval, 0
	stop2, _ := h2.run()
	defer stop2()
	h2.waitIdle()
	h2.clk.Advance(expected.Add(config.MinFeedInterval).Sub(h2.clk.Now()) - time.Second)
	time.Sleep(20 * time.Millisecond)
	if n := h2.doer.count(); n != 0 {
		t.Fatalf("%d requests before expected start + 30 min", n)
	}
	h2.clk.Advance(time.Second)
	h2.waitCalls(1)
}

func TestFailureSchedulesNextPoll(t *testing.T) {
	attempt := t0.Add(6 * time.Minute)
	cases := []struct {
		name    string
		reply   reply
		blocked time.Time
		next    time.Duration // after the attempt
		status  string
	}{
		{"5xx", reply{class: tracker.ClassTransient}, time.Time{}, 30 * time.Minute, "transient"},
		{"block page", reply{body: "<html>blocked</html>", class: tracker.ClassOK}, attempt.Add(25 * time.Minute), 30 * time.Minute, "block_page"},
		{"rate limited for an hour", reply{class: tracker.ClassRateLimited}, attempt.Add(time.Hour), time.Hour, "rate_limited"},
		{"gate already blocked, nothing sent", reply{err: &tracker.ErrBlocked{Until: attempt.Add(3 * time.Hour), Reason: "challenge"}}, time.Time{}, 3 * time.Hour, "blocked"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, nil, c.reply)
			h.blocked = c.blocked
			stop, _ := h.run()
			defer stop()
			h.waitIdle()
			h.clk.Advance(6 * time.Minute)
			h.waitCalls(1)
			h.waitIdle()
			st := h.state()
			if want := attempt.Add(c.next); !st.NextPollAt.Equal(want) {
				t.Errorf("NextPollAt = %s, want %s", st.NextPollAt, want)
			}
			if st.NextPollAt.Before(st.LastAttemptAt.Add(config.MinFeedInterval)) {
				t.Errorf("next poll %s is under 30 minutes after the attempt %s", st.NextPollAt, st.LastAttemptAt)
			}
			if st.LastStatus != c.status || st.Failures != 1 {
				t.Errorf("status %q failures %d, want %q 1", st.LastStatus, st.Failures, c.status)
			}
			if h.rows() != 0 || !st.LastSuccessAt.IsZero() || len(st.LastIDs) != 0 {
				t.Errorf("a failed poll changed the store: rows %d, state %+v", h.rows(), st)
			}
		})
	}
}

func TestRepeatedTransientFailuresBackOff(t *testing.T) {
	h := newHarness(t, nil, reply{class: tracker.ClassTransient})
	stop, _ := h.run()
	defer stop()
	h.waitIdle()
	h.clk.Advance(6 * time.Minute)
	var gaps []time.Duration
	for n := 1; n <= 4; n++ {
		h.waitCalls(n)
		h.waitIdle()
		st := h.state()
		gaps = append(gaps, st.NextPollAt.Sub(st.LastAttemptAt))
		h.clk.Advance(st.NextPollAt.Sub(h.clk.Now()))
	}
	// rnd 0.5: block = 0.75 d, floored at 30 min: 30 min, 45 min, 90 min, 180 min.
	want := []time.Duration{30 * time.Minute, 45 * time.Minute, 90 * time.Minute, 180 * time.Minute}
	for i := range want {
		if gaps[i] != want[i] {
			t.Errorf("gap after failure %d = %s, want %s", i+1, gaps[i], want[i])
		}
	}
}

func TestJitterNeverGivesAGapUnderThirtyMinutes(t *testing.T) {
	for _, c := range []struct{ interval, jitter time.Duration }{
		{2 * time.Hour, 10 * time.Minute}, {30 * time.Minute, 10 * time.Minute}, {35 * time.Minute, 30 * time.Minute}, {time.Minute, time.Hour},
	} {
		p := New(Config{Feed: adapter.FeedConfig{Interval: c.interval, Jitter: c.jitter}})
		lo, hi := time.Duration(1<<62), time.Duration(0)
		for range 10000 {
			d := p.nextInterval()
			if d < config.MinFeedInterval {
				t.Fatalf("interval %s jitter %s drew %s, under 30 minutes", c.interval, c.jitter, d)
			}
			lo, hi = min(lo, d), max(hi, d)
		}
		base := max(c.interval, config.MinFeedInterval)
		if hi > base+c.jitter {
			t.Errorf("interval %s jitter %s drew %s, above interval + jitter", c.interval, c.jitter, hi)
		}
		if c.jitter > 0 && c.interval >= time.Hour && (hi-lo) < c.jitter {
			t.Errorf("interval %s jitter %s: draws spanned only %s, jitter is not applied", c.interval, c.jitter, hi-lo)
		}
	}
}

func TestChannelTTLRaisesTheInterval(t *testing.T) {
	for _, c := range []struct {
		minutes string
		want    time.Duration
	}{
		{"300", 5 * time.Hour},
		{"1441", 24 * time.Hour},
		{"200000000", 24 * time.Hour},
	} {
		t.Run(c.minutes, func(t *testing.T) {
			body := strings.Replace(feedXML(1), "<ttl>120</ttl>", "<ttl>"+c.minutes+"</ttl>", 1)
			h := newHarness(t, nil, reply{body: body, class: tracker.ClassOK})
			stop, _ := h.run()
			defer stop()
			h.waitIdle()
			h.clk.Advance(6 * time.Minute)
			h.waitCalls(1)
			h.waitIdle()
			if got, want := h.state().NextPollAt, t0.Add(6*time.Minute+c.want); !got.Equal(want) {
				t.Fatalf("NextPollAt = %s, want %s", got, want)
			}
		})
	}
}

func TestFirstPollStoresItemsAndRecordsNoGap(t *testing.T) {
	h := newHarness(t, nil, reply{body: feedXML(idRange(1, 50)...), class: tracker.ClassOK})
	var enriched int
	h.cfg.Enrich = func(r model.Release) model.Release { enriched++; r.TVDBID = new(int64); return r }
	stop, _ := h.run()
	defer stop()
	h.waitIdle()
	h.clk.Advance(6 * time.Minute)
	h.waitCalls(1)
	h.waitIdle()

	if got := h.rows(); got != 50 {
		t.Fatalf("stored %d releases, want 50", got)
	}
	if enriched != 50 {
		t.Errorf("enricher ran %d times, want 50", enriched)
	}
	gaps, err := h.store.Gaps(context.Background())
	if err != nil || len(gaps) != 0 {
		t.Fatalf("first poll recorded gaps %v (err %v)", gaps, err)
	}
	st := h.state()
	if st.MaxTorrentID != 50 || len(st.LastIDs) != 50 || st.LastStatus != "ok" || st.Failures != 0 || !st.LastSuccessAt.Equal(t0.Add(6*time.Minute)) {
		t.Fatalf("state after success: %+v", st)
	}
	hits, _ := h.store.Latest(context.Background(), store.Filter{}, 1)
	if r := hits[0].Release; r.Source != "feed:latest" || r.CategoryID == nil || *r.CategoryID != 5 {
		t.Fatalf("release = %+v", r)
	}
}

func TestGapDetectionUsesOverlap(t *testing.T) {
	prev := store.FeedState{LastSuccessAt: t0.Add(-2 * time.Hour), LastAttemptAt: t0.Add(-2 * time.Hour), NextPollAt: t0.Add(-time.Minute), MaxTorrentID: 50, LastIDs: idRange(1, 50)}
	cases := []struct {
		name string
		ids  []int64
		gaps []store.Gap
	}{
		{"full window above the previous max", idRange(101, 150), []store.Gap{{Feed: "latest", FromID: 50, ToID: 101}}},
		{"full window overlapping the previous ids", idRange(41, 90), nil},
		{"a late-approved old id inside a full window still overlaps", append(idRange(101, 148), 3, 2), nil},
		{"partial window with no overlap is not a gap", idRange(101, 130), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, nil, reply{body: feedXML(c.ids...), class: tracker.ClassOK})
			h.seed(prev)
			stop, _ := h.run()
			defer stop()
			h.waitIdle()
			h.clk.Advance(6 * time.Minute)
			h.waitCalls(1)
			h.waitIdle()
			got, err := h.store.Gaps(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.gaps) {
				t.Fatalf("gaps = %+v, want %d", got, len(c.gaps))
			}
			for i, g := range c.gaps {
				if got[i].Feed != g.Feed || got[i].FromID != g.FromID || got[i].ToID != g.ToID || !got[i].DetectedAt.Equal(t0.Add(6*time.Minute)) {
					t.Errorf("gap = %+v, want %+v", got[i], g)
				}
			}
			if h.state().MaxTorrentID < c.ids[0] && c.ids[0] > 50 {
				t.Errorf("MaxTorrentID not advanced: %+v", h.state())
			}
		})
	}
}

func TestEmptyReplyPreservesLastIDsForGapDetection(t *testing.T) {
	seededPrev := store.FeedState{
		LastSuccessAt: t0.Add(-2 * time.Hour),
		LastAttemptAt: t0.Add(-2 * time.Hour),
		NextPollAt:    t0.Add(-time.Minute),
		MaxTorrentID:  50,
		LastIDs:       idRange(1, 50),
	}
	cases := []struct {
		name        string
		seed        *store.FeedState
		secondIDs   []int64
		wantFirst   int
		wantSecond  int
		wantGaps    []store.Gap
		wantMaxID   int64
		wantLastLen int
	}{
		{
			name:        "empty reply followed by non-overlapping full reply records gap",
			seed:        &seededPrev,
			secondIDs:   idRange(101, 150),
			wantFirst:   50,
			wantSecond:  50,
			wantGaps:    []store.Gap{{Feed: "latest", FromID: 50, ToID: 101}},
			wantMaxID:   150,
			wantLastLen: 50,
		},
		{
			name:        "empty reply followed by overlapping reply records no gap",
			seed:        &seededPrev,
			secondIDs:   idRange(41, 90),
			wantFirst:   50,
			wantSecond:  50,
			wantGaps:    nil,
			wantMaxID:   90,
			wantLastLen: 50,
		},
		{
			name:        "empty first poll on a new feed records no false gap",
			seed:        nil,
			secondIDs:   idRange(101, 150),
			wantFirst:   0,
			wantSecond:  50,
			wantGaps:    nil,
			wantMaxID:   150,
			wantLastLen: 50,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, nil,
				reply{body: feedXML(), class: tracker.ClassOK},
				reply{body: feedXML(c.secondIDs...), class: tracker.ClassOK},
			)
			if c.seed != nil {
				h.seed(*c.seed)
			}
			stop, _ := h.run()
			defer stop()

			h.waitIdle()
			h.clk.Advance(6 * time.Minute)
			h.waitCalls(1)
			h.waitIdle()

			afterEmpty := h.state()
			if afterEmpty.LastStatus != "ok" || afterEmpty.LastSuccessAt.IsZero() {
				t.Fatalf("state after empty poll = %+v, want ok success", afterEmpty)
			}
			if len(afterEmpty.LastIDs) != c.wantFirst {
				t.Errorf("len(LastIDs) after empty poll = %d, want %d", len(afterEmpty.LastIDs), c.wantFirst)
			}
			if gaps, err := h.store.Gaps(context.Background()); err != nil || len(gaps) != 0 {
				t.Fatalf("gaps after empty poll = %+v (err %v), want none", gaps, err)
			}

			secondAt := afterEmpty.NextPollAt
			h.clk.Advance(secondAt.Sub(h.clk.Now()))
			h.waitCalls(2)
			h.waitIdle()

			got, err := h.store.Gaps(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.wantGaps) {
				t.Fatalf("gaps after second poll = %+v, want %d", got, len(c.wantGaps))
			}
			for i, w := range c.wantGaps {
				if got[i].Feed != w.Feed || got[i].FromID != w.FromID || got[i].ToID != w.ToID || !got[i].DetectedAt.Equal(secondAt) {
					t.Errorf("gap[%d] = %+v, want %+v at %s", i, got[i], w, secondAt)
				}
			}

			afterSecond := h.state()
			if len(afterSecond.LastIDs) != c.wantLastLen || afterSecond.MaxTorrentID != c.wantMaxID {
				t.Fatalf("state after second poll = %+v, want len(LastIDs)=%d MaxTorrentID=%d", afterSecond, c.wantLastLen, c.wantMaxID)
			}
		})
	}
}

func TestWindowCoverageIsComputed(t *testing.T) {
	items := func(ids ...int64) []adapter.Item {
		var out []adapter.Item
		for i, id := range ids {
			out = append(out, adapter.Item{TorrentID: id, PublishedAt: t0.Add(-time.Duration(i) * 90 * time.Minute)})
		}
		return out
	}
	if got := windowHours(items(3, 2, 1)); got != 3 {
		t.Errorf("3 items 90 min apart: %v hours, want 3", got)
	}
	if got := windowHours(items(1)); got != 0 {
		t.Errorf("one item: %v", got)
	}
	if got := windowHours(nil); got != 0 {
		t.Errorf("no items: %v", got)
	}
}

func TestBlockPageLeavesTheStoreUnchanged(t *testing.T) {
	h := newHarness(t, nil,
		reply{body: feedXML(idRange(1, 10)...), class: tracker.ClassOK},
		reply{body: "<!DOCTYPE html><html><title>Just a moment...</title></html>", class: tracker.ClassOK})
	stop, _ := h.run()
	defer stop()
	h.waitIdle()
	h.clk.Advance(6 * time.Minute)
	h.waitCalls(1)
	h.waitIdle()
	before := h.state()
	if h.rows() != 10 {
		t.Fatal("first poll did not store")
	}
	h.clk.Advance(before.NextPollAt.Sub(h.clk.Now()))
	h.waitCalls(2)
	h.waitIdle()
	after := h.state()
	if h.rows() != 10 {
		t.Errorf("a block page changed the store: %d rows", h.rows())
	}
	if !after.LastSuccessAt.Equal(before.LastSuccessAt) || after.MaxTorrentID != before.MaxTorrentID || len(after.LastIDs) != 10 {
		t.Errorf("a block page changed the success state: %+v -> %+v", before, after)
	}
	if after.LastStatus != "block_page" || after.Failures != 1 {
		t.Errorf("state = %+v", after)
	}
}

func TestAuthFailureStopsThePoller(t *testing.T) {
	h := newHarness(t, nil, reply{class: tracker.ClassAuthFailed})
	p := New(h.cfg)
	errc := make(chan error, 1)
	go func() { errc <- p.Run(context.Background()) }()
	h.waitIdle()
	h.clk.Advance(6 * time.Minute)
	var af *tracker.ErrAuthFailed
	select {
	case err := <-errc:
		if !errors.As(err, &af) {
			t.Fatalf("Run returned %v, want ErrAuthFailed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("poller kept running after the credentials were rejected")
	}
	if h.state().LastStatus != "auth_failed" {
		t.Errorf("state = %+v", h.state())
	}
}

func TestShutdownGivesAnInFlightPollTenSeconds(t *testing.T) {
	for _, finishes := range []bool{true, false} {
		t.Run(fmt.Sprintf("finishes=%v", finishes), func(t *testing.T) {
			h := newHarness(t, nil, reply{body: feedXML(1, 2, 3), class: tracker.ClassOK})
			inflight, release := make(chan struct{}), make(chan struct{})
			h.doer.block = func(ctx context.Context) {
				close(inflight)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- New(h.cfg).Run(ctx) }()
			h.waitIdle()
			h.clk.Advance(6 * time.Minute)
			<-inflight
			cancel() // SIGTERM
			h.clk.WaitForWaiters(t, 1)
			h.clk.Advance(9 * time.Second)
			select {
			case <-done:
				t.Fatal("the poll was cut off before the 10 second grace")
			case <-time.After(30 * time.Millisecond):
			}
			if finishes {
				close(release)
			} else {
				h.clk.Advance(2 * time.Second)
			}
			if err := <-done; err != nil {
				t.Fatalf("Run = %v", err)
			}
			if finishes && h.rows() != 3 {
				t.Errorf("a poll that finished inside the grace stored %d rows, want 3", h.rows())
			}
			if !finishes && h.rows() != 0 {
				t.Errorf("a cancelled poll stored %d rows", h.rows())
			}
			if st := h.state(); st.LastAttemptAt.IsZero() {
				t.Error("write-ahead state missing")
			}
		})
	}
}

func TestFeedPollDoesNotReplaceTMDBMatchWithNameMatch(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, reply{body: feedXML(1), class: tracker.ClassOK})

	// Feed item 1 has title "Show 1 S01E01 [720p]" (name fold " show 1 ").
	// Series 100 matches " show 1 " by name, while series 200 matches TMDB id 555.
	series := []store.Series{
		{TVDBID: 100, TMDBID: 0, Title: "Show 1", SeriesType: "standard", TitlesFold: []string{" show 1 "}},
		{TVDBID: 200, TMDBID: 555, Title: "Other Series", SeriesType: "standard", TitlesFold: []string{" other series "}},
	}
	if _, err := h.store.ReplaceCatalogueUmbrellaAndTVDB(ctx, series, nil, t0, nil); err != nil {
		t.Fatal(err)
	}
	cat := catalogue.New(h.store, "https://sonarr.example.invalid", "PLACEHOLDERKEY")
	if err := cat.Load(ctx); err != nil {
		t.Fatal(err)
	}

	// Seed imported release 1 with TMDB 555 resolved to TVDB 200 (source catalogue).
	tmdb := int64(555)
	tvdb := int64(200)
	imp := model.Release{
		TorrentID: 1, RawTitle: "Show 1 S01E01 [720p]", Type: "HD720p", SizeBytes: 1 << 30,
		PublishedAt: t0, Source: "import", FirstSeenAt: t0, LastSeenAt: t0, SeenCount: 1,
		TMDBID: &tmdb, TVDBID: &tvdb, TVDBSource: model.TVDBSourceCatalogue,
	}
	if _, err := h.store.UpsertImported(ctx, []model.Release{imp}, h.cfg.Keys); err != nil {
		t.Fatal(err)
	}

	h.cfg.Keys = func(r model.Release) model.Keys {
		name := strings.ToLower(strings.SplitN(r.RawTitle, " S", 2)[0])
		return model.Keys{NameFold: " " + name + " ", Forms: model.FormStandard, Version: 1, ProfileHash: "h1"}
	}
	h.cfg.Enrich = func(r model.Release) model.Release {
		cat.Matcher().Annotate(&r, h.cfg.Keys(r))
		return r
	}

	stop, _ := h.run()
	defer stop()
	h.waitIdle()
	h.clk.Advance(6 * time.Minute)
	h.waitCalls(1)
	h.waitIdle()

	got, err := h.store.Get(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Release.Source != "feed:latest" {
		t.Fatalf("Source = %q, want feed:latest", got.Release.Source)
	}
	if got.Release.TMDBID == nil || *got.Release.TMDBID != 555 {
		t.Fatalf("TMDBID = %v, want 555", got.Release.TMDBID)
	}
	if got.Release.TVDBID == nil || *got.Release.TVDBID != 200 || got.Release.TVDBSource != model.TVDBSourceCatalogue {
		t.Fatalf("TVDB = (%v, %q), want (200, %q) — feed poll replaced TMDB match with name match", got.Release.TVDBID, got.Release.TVDBSource, model.TVDBSourceCatalogue)
	}
}

var _ = ratelimit.SystemClock{}
