package qbit

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const maxSends = 3

// timing is how a watch paces itself. Tests shorten it.
type timing struct {
	fast, slow time.Duration // between reads, before and after fastFor
	fastFor    time.Duration
	deadline   time.Duration
	resend     time.Duration // least time between two sends of one rename
}

// The fast phase exists because a small file can download in seconds: the rename has to be in place
// before Sonarr's first look at the finished download.
var defaultTiming = timing{fast: 250 * time.Millisecond, slow: 2 * time.Second, fastFor: 30 * time.Second, deadline: 10 * time.Minute, resend: 2 * time.Second}

// Renamer watches for served torrents to appear in qBittorrent and renames them.
type Renamer struct {
	c           *Client
	category    string
	keepSeeding bool
	log         *slog.Logger
	count       func(result string)
	now         func() time.Time
	timing      timing

	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	mu       sync.Mutex
	closed   bool
	active   map[string]*watch
	failedAt time.Time
}

// NewRenamer builds a Renamer that touches only torrents in category. keepSeeding also lifts the global
// inactive-seeding limit from them, which would stop a torrent nobody is downloading long before the
// seeding time its indexer asks for. count receives each watch's
// result; it may be nil.
func NewRenamer(c *Client, category string, keepSeeding bool, log *slog.Logger, count func(string)) *Renamer {
	if count == nil {
		count = func(string) {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Renamer{c: c, category: category, keepSeeding: keepSeeding, log: log, count: count, now: time.Now, timing: defaultTiming, ctx: ctx, cancel: cancel, active: map[string]*watch{}}
}

// Watch starts renaming a torrent in the background. A different job for the same infohash
// replaces an earlier one; the same job again changes nothing. It does nothing after Close.
func (r *Renamer) Watch(j Job) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || j.Title == "" && !r.keepSeeding {
		return
	}
	if old := r.active[j.Infohash]; old != nil {
		if old.job == j {
			return // a repeated download; a new watch would plan from half-renamed paths
		}
		old.cancel()
	}
	ctx, cancel := context.WithTimeout(r.ctx, r.timing.deadline)
	w := &watch{r: r, job: j, cancel: cancel, start: time.Now(), sends: map[int]*sent{}}
	r.active[j.Infohash] = w
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer cancel()
		result := w.run(ctx)
		r.mu.Lock()
		if r.active[j.Infohash] == w {
			delete(r.active, j.Infohash)
		}
		r.mu.Unlock()
		if result != "" {
			w.end(result)
		}
	}()
}

// FailedAt is the time of the last failed rename if no later rename succeeded, or the zero time.
func (r *Renamer) FailedAt() time.Time {
	if r == nil {
		return time.Time{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failedAt
}

func (r *Renamer) recordOutcome(result string, hadErr bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch result {
	case "failed":
		r.failedAt = r.now().UTC()
	case "absent":
		if hadErr {
			r.failedAt = r.now().UTC()
		}
	case "renamed", "unchanged":
		r.failedAt = time.Time{}
	}
}

// Close stops every watch and waits for them.
func (r *Renamer) Close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.cancel()
	r.wg.Wait()
}

// sent records the sends of one rename.
type sent struct {
	n    int
	last time.Time
}

// The sends keys of the display name and the share limits; a file's key is its index.
const (
	displayName = -1
	shareLimits = -2
)

type watch struct {
	r       *Renamer
	job     Job
	cancel  context.CancelFunc
	start   time.Time
	seen    bool     // the torrent has been read in the category
	planned bool     // targets is set
	targets []string // wanted paths by file index; nil when no file moves
	sends   map[int]*sent
	lastErr error
}

// run repeats step until it is done, the deadline passes, or the watch is replaced or closed,
// returning the outcome or "" when replaced or closed.
func (w *watch) run(ctx context.Context) string {
	for !w.step(ctx) {
		wait := w.r.timing.slow
		if time.Since(w.start) < w.r.timing.fastFor {
			wait = w.r.timing.fast
		}
		select {
		case <-ctx.Done():
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return ""
			}
			if w.seen {
				return "failed"
			}
			return "absent"
		case <-time.After(wait):
		}
	}
	if len(w.sends) == 0 {
		return "unchanged"
	}
	return "renamed"
}

func sanitizeLogValue(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func (w *watch) end(result string) {
	lvl, attrs := slog.LevelInfo, []any{"id", w.job.ReleaseID, "result", result, "title", sanitizeLogValue(w.job.Title), "ms", time.Since(w.start).Milliseconds()}
	if result == "failed" || result == "absent" {
		lvl = slog.LevelWarn
		if w.lastErr != nil {
			attrs = append(attrs, "err", w.lastErr)
		}
	}
	w.r.log.Log(context.Background(), lvl, "torrent rename ended", attrs...)
	w.r.recordOutcome(result, w.lastErr != nil)
	w.r.count(result)
}

// step reads the torrent and sends every rename it still needs. It is done when a read shows nothing
// left to rename: a rename qBittorrent accepted has not happened until it is read back.
func (w *watch) step(ctx context.Context) bool {
	c, hash := w.r.c, w.job.Infohash
	t, ok, err := c.Torrent(ctx, hash)
	if err != nil {
		if ctx.Err() == nil {
			w.lastErr = err
		}
		return false
	}
	if !w.seen {
		w.lastErr = nil
	}
	if !ok || t.Category != w.r.category {
		return false
	}
	w.seen = true
	files, err := c.Files(ctx, hash)
	if err != nil {
		if ctx.Err() == nil {
			w.lastErr = err
		}
		return false
	}
	if len(files) == 0 {
		return false // not loaded yet
	}
	if !w.planned { // once, because a half-applied plan cannot be worked out again
		w.planned, w.targets = true, plan(files, w.job)
	}
	done := true
	if w.r.keepSeeding && t.inactiveLimited() {
		done = false
		w.send(shareLimits, func() error { return c.LiftInactiveLimit(ctx, hash, t) })
	}
	if w.job.Title != "" && t.Name != w.job.Title {
		done = false
		w.send(displayName, func() error { return c.Rename(ctx, hash, w.job.Title) })
	}
	for i, want := range w.targets {
		if i < len(files) && files[i] != want {
			done = false
			w.send(i, func() error { return c.RenameFile(ctx, hash, files[i], want) })
		}
	}
	return done
}

// send makes one rename call, at most maxSends times and no closer than resend apart. A call that
// qBittorrent did not answer does not count.
func (w *watch) send(key int, call func() error) {
	s := w.sends[key]
	if s == nil {
		s = &sent{}
		w.sends[key] = s
	}
	if s.n >= maxSends || s.n > 0 && time.Since(s.last) < w.r.timing.resend {
		return
	}
	err := call()
	if err != nil {
		w.lastErr = err
		var status statusError
		if !errors.As(err, &status) || status >= 500 {
			return
		}
	}
	s.n, s.last = s.n+1, time.Now()
}
