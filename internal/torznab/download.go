package torznab

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"

	"github.com/rknightion/rss2torznab/internal/qbit"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

const (
	// fetchBudget bounds one site fetch: up to 70 s waiting for the gate, then a 20 s fetch.
	fetchBudget = 90 * time.Second
	// ShutdownGrace is how long an in-flight download fetch may run after shutdown starts.
	ShutdownGrace = 10 * time.Second
	// pushbackRetry is the Retry-After for a site push-back that carried no time of its own. The next
	// request meets the gate's block and gets the exact remaining time.
	pushbackRetry = 30 * time.Minute
	// refusedFor is how long a release the site refused is answered without asking the site again.
	refusedFor    = time.Hour
	cacheMax      = 128
	cacheMaxBytes = 64 << 20
)

type cached struct {
	body []byte
	hash string
	exp  time.Time
}

// outcome is what every request waiting on one fetch receives.
type outcome struct {
	status     int
	retryAfter time.Duration
	body       []byte
	hash       string
	metric     string
}

type downloader struct {
	s          *Server
	group      singleflight.Group
	mu         sync.Mutex
	cache      map[int64]cached // validated torrent bytes, in memory only
	cacheBytes int
	maxEntries int
	maxBytes   int
	// refused holds the releases the site refused, until the time each may be asked for again.
	refused      map[int64]time.Time
	shuttingDown bool
	gateCtx      context.Context
	gateCancel   context.CancelFunc
	graceCtx     context.Context
	graceCancel  context.CancelFunc
	wg           sync.WaitGroup
}

func newDownloader(s *Server) *downloader {
	gateCtx, gateCancel := context.WithCancel(context.Background())
	graceCtx, graceCancel := context.WithCancel(context.Background())
	return &downloader{
		s:           s,
		cache:       map[int64]cached{},
		maxEntries:  cacheMax,
		maxBytes:    cacheMaxBytes,
		refused:     map[int64]time.Time{},
		gateCtx:     gateCtx,
		gateCancel:  gateCancel,
		graceCtx:    graceCtx,
		graceCancel: graceCancel,
	}
}

func (d *downloader) beginFetch() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.shuttingDown {
		return false
	}
	d.wg.Add(1)
	return true
}

func (d *downloader) shutdown(ctx context.Context) error {
	d.mu.Lock()
	if !d.shuttingDown {
		d.shuttingDown = true
		d.gateCancel()
	}
	d.mu.Unlock()

	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()

	timer := time.NewTimer(d.s.cfg.ShutdownGrace)
	defer timer.Stop()

	var err error
	select {
	case <-done:
		d.graceCancel()
		return nil
	case <-timer.C:
		err = context.DeadlineExceeded
	case <-ctx.Done():
		err = ctx.Err()
	}
	d.graceCancel()
	<-done
	return err
}

// Shutdown stops new and gate-queued download fetches, then waits for in-flight fetches up to the
// server's ShutdownGrace or ctx's deadline, whichever comes first.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.dl.shutdown(ctx)
}

func (d *downloader) removeLocked(id int64) {
	c, ok := d.cache[id]
	if !ok {
		return
	}
	d.cacheBytes -= len(c.body)
	delete(d.cache, id)
}

func (d *downloader) cached(id int64) (cached, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c, ok := d.cache[id]
	if !ok {
		return cached{}, false
	}
	if !d.s.cfg.Now().Before(c.exp) {
		d.removeLocked(id)
		return cached{}, false
	}
	return c, true
}

func (d *downloader) isRefused(id int64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	until, ok := d.refused[id]
	if ok && !d.s.cfg.Now().Before(until) {
		delete(d.refused, id)
		return false
	}
	return ok
}

func (d *downloader) refuse(id int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refused[id] = d.s.cfg.Now().Add(refusedFor)
}

func (d *downloader) put(id int64, body []byte, hash string) {
	now := d.s.cfg.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, c := range d.cache {
		if !now.Before(c.exp) {
			d.removeLocked(k)
		}
	}
	if d.maxEntries <= 0 || len(body) > d.maxBytes {
		d.removeLocked(id)
		return
	}
	d.removeLocked(id)
	for len(d.cache) > 0 && (len(d.cache) >= d.maxEntries || d.cacheBytes+len(body) > d.maxBytes) {
		var oldest int64
		var when time.Time
		first := true
		for k, c := range d.cache {
			if first || c.exp.Before(when) || (c.exp.Equal(when) && k < oldest) {
				oldest, when, first = k, c.exp, false
			}
		}
		d.removeLocked(oldest)
	}
	d.cache[id] = cached{body: body, hash: hash, exp: now.Add(d.s.cfg.CacheTTL)}
	d.cacheBytes += len(body)
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	if !s.keyOK(r.URL.Query().Get("apikey")) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.downloadMetric(r.Context(), "not_found")
		http.NotFound(w, r)
		return
	}
	s.serveTorrent(w, r, id, s.renameJob(r, id))
}

// servedTitleRE is what a rendered title can be. A longer or odder one is served but not renamed.
var servedTitleRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)

// renameJob returns the callback that hands the grabbed torrent to the renamer, or nil when there is
// none. The title is the one the download URL carries; without a usable one the job renames nothing.
func (s *Server) renameJob(r *http.Request, id int64) func(infohash string) {
	if s.d.Renamer == nil {
		return nil
	}
	name, form := r.URL.Query().Get("name"), r.URL.Query().Get("form")
	job := qbit.Job{ReleaseID: id}
	switch {
	case name == "":
	case !servedTitleRE.MatchString(name):
		s.log.WarnContext(r.Context(), "served title cannot be used as a file name; not renaming", "id", id)
	case form == "pack":
		job.Title = name
	case form == "standard" || form == "daily" || form == "umbrella":
		job.Title, job.Files = name, true
	}
	return func(infohash string) {
		job.Infohash = infohash
		s.d.Renamer.Watch(job)
	}
}

// ServeTorrent answers with one torrent file, from the cache or through the tracker gate. It does no
// authentication: the caller must have done it.
func (s *Server) ServeTorrent(w http.ResponseWriter, r *http.Request, id int64) {
	s.serveTorrent(w, r, id, nil)
}

// serveTorrent calls before, when it is set, with the infohash just before it answers with a torrent.
func (s *Server) serveTorrent(w http.ResponseWriter, r *http.Request, id int64, before func(infohash string)) {
	serve := func(body []byte, hash string) {
		if before != nil {
			before(hash)
		}
		writeTorrent(w, id, body)
	}
	trace.SpanFromContext(r.Context()).SetAttributes(semconv.ReleaseIDKey.Int64(id))
	hit, err := s.d.Releases.Get(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.downloadMetric(r.Context(), "not_found")
		http.NotFound(w, r)
		return
	case err != nil:
		s.log.ErrorContext(r.Context(), "download lookup failed", "id", id, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	case hit.Release.GoneAt != nil:
		s.downloadMetric(r.Context(), "gone")
		http.NotFound(w, r)
		return
	}
	if c, ok := s.dl.cached(id); ok {
		s.downloadMetric(r.Context(), "cache")
		serve(c.body, c.hash)
		return
	}
	// The fetch runs on a context that outlives this request, so a client that gives up (Prowlarr
	// times out at 100 s) does not waste a site request that has started.
	bg := context.WithoutCancel(r.Context())
	ch := s.dl.group.DoChan(strconv.FormatInt(id, 10), func() (any, error) { return s.fetchTorrent(bg, id), nil })
	select {
	case <-r.Context().Done():
		return
	case res := <-ch:
		o := res.Val.(outcome)
		s.downloadMetric(r.Context(), o.metric)
		switch o.status {
		case http.StatusOK:
			serve(o.body, o.hash)
		case http.StatusTooManyRequests:
			secs := max(1, int((o.retryAfter+time.Second-1)/time.Second))
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			http.Error(w, "tracker busy", o.status)
		default:
			http.Error(w, http.StatusText(o.status), o.status)
		}
	}
}

func writeTorrent(w http.ResponseWriter, id int64, body []byte) {
	w.Header().Set("Content-Type", "application/x-bittorrent")
	w.Header().Set("Content-Disposition", `attachment; filename="`+strconv.FormatInt(id, 10)+`.torrent"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// fetchTorrent fetches, validates and records one torrent through the tracker client.
func (s *Server) fetchTorrent(parent context.Context, id int64) outcome {
	if c, ok := s.dl.cached(id); ok { // a flight that finished just before this one started
		return outcome{status: http.StatusOK, body: c.body, hash: c.hash, metric: "cache"}
	}
	if s.dl.isRefused(id) {
		return outcome{status: http.StatusNotFound, metric: "refused"}
	}
	if !s.dl.beginFetch() {
		return outcome{status: http.StatusServiceUnavailable, metric: "transient"}
	}
	defer s.dl.wg.Done()

	fetchCtx, cancelFetch := context.WithCancel(parent)
	defer cancelFetch()
	stopGrace := context.AfterFunc(s.dl.graceCtx, cancelFetch)
	defer stopGrace()

	ctx, cancel := context.WithTimeout(fetchCtx, fetchBudget)
	defer cancel()
	var hash string
	accept := func(b []byte) error {
		h, err := s.d.Source.ValidateTorrent(b)
		if err == nil {
			hash = h
		}
		return err
	}
	resp, err := s.d.Fetch.Do(tracker.WithGateContext(ctx, s.dl.gateCtx), tracker.PurposeDownload, s.d.Source.DownloadURL(id), s.cfg.WaitMax, accept)
	if err != nil {
		var blocked *tracker.ErrBlocked
		var long *tracker.ErrWaitTooLong
		var auth *tracker.ErrAuthFailed
		switch {
		case errors.As(err, &blocked):
			return outcome{status: http.StatusTooManyRequests, retryAfter: blocked.Until.Sub(s.cfg.Now()), metric: "blocked"}
		case errors.As(err, &long):
			return outcome{status: http.StatusTooManyRequests, retryAfter: long.ExpectedStart.Sub(s.cfg.Now()), metric: "wait_too_long"}
		case errors.As(err, &auth):
			return outcome{status: http.StatusServiceUnavailable, metric: "auth_failed"}
		}
		s.log.WarnContext(parent, "torrent fetch failed", "id", id, "err", err)
		return outcome{status: http.StatusBadGateway, metric: "transient"}
	}
	switch resp.Class {
	case tracker.ClassOK:
		if hash == "" { // the client did not run accept; validate here
			h, verr := s.d.Source.ValidateTorrent(resp.Body)
			if verr != nil {
				return outcome{status: http.StatusTooManyRequests, retryAfter: pushbackRetry, metric: "block_page"}
			}
			hash = h
		}
		// Record the infohash before caching, so a retry answered from the cache always finds it.
		if err := s.d.Releases.SetInfohash(context.WithoutCancel(ctx), id, hash); err != nil {
			s.log.Warn("record infohash failed", "id", id, "err", err)
		}
		s.dl.put(id, resp.Body, hash)
		return outcome{status: http.StatusOK, body: resp.Body, hash: hash, metric: "ok"}
	case tracker.ClassGone:
		if err := s.d.Releases.MarkGone(context.WithoutCancel(ctx), id, s.cfg.Now()); err != nil {
			s.log.WarnContext(parent, "mark gone failed", "id", id, "err", err)
		}
		return outcome{status: http.StatusNotFound, metric: "gone"}
	case tracker.ClassRefused:
		// 404, so Sonarr drops this release instead of failing the whole indexer.
		s.dl.refuse(id)
		return outcome{status: http.StatusNotFound, metric: "refused"}
	case tracker.ClassAuthFailed:
		return outcome{status: http.StatusServiceUnavailable, metric: "auth_failed"}
	case tracker.ClassRateLimited, tracker.ClassChallenge, tracker.ClassBlockPage:
		return outcome{status: http.StatusTooManyRequests, retryAfter: retryAfter(resp.Header, s.cfg.Now()), metric: "pushback"}
	default:
		return outcome{status: http.StatusBadGateway, metric: "transient"}
	}
}

// retryAfter reads Retry-After (seconds or an HTTP date), or falls back to pushbackRetry.
func retryAfter(h http.Header, now time.Time) time.Duration {
	v := h.Get("Retry-After")
	if n, ok := nonNeg(v); ok {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return pushbackRetry
}
