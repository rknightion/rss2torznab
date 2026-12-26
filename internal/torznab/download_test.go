package torznab

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/testutil"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

type cacheTestSource struct{}

func (cacheTestSource) DownloadURL(id int64) string {
	return fmt.Sprintf("https://tracker.example.invalid/torrent/download/%d.PLACEHOLDERKEY", id)
}

func (cacheTestSource) ValidateTorrent(b []byte) (string, error) {
	if !bytes.HasPrefix(b, []byte("d8:")) {
		return "", fmt.Errorf("not a torrent")
	}
	return "0123456789abcdef0123456789abcdef01234567", nil
}

type cacheTestFetch struct {
	mu    sync.Mutex
	calls int
	class tracker.Class
	body  map[int64][]byte
}

func (f *cacheTestFetch) Do(_ context.Context, _ tracker.Purpose, url string, _ time.Duration, accept func([]byte) error) (tracker.Response, error) {
	f.mu.Lock()
	f.calls++
	class := f.class
	var id int64
	_, _ = fmt.Sscanf(url, "https://tracker.example.invalid/torrent/download/%d.", &id)
	b := bytes.Clone(f.body[id])
	f.mu.Unlock()
	if class == 0 {
		class = tracker.ClassOK
	}
	resp := tracker.Response{Status: http.StatusOK, Class: class, Body: b}
	if class == tracker.ClassOK && accept != nil {
		if err := accept(resp.Body); err != nil {
			resp.Class = tracker.ClassBlockPage
		}
	}
	return resp, nil
}

func (f *cacheTestFetch) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func torrentOfSize(n int, tag byte) []byte {
	const prefix = "d8:announce3:url"
	if n < len(prefix)+1 {
		panic("torrent test body too small")
	}
	b := make([]byte, n)
	copy(b, prefix)
	for i := len(prefix); i < n-1; i++ {
		b[i] = tag
	}
	b[n-1] = 'e'
	return b
}

type cacheHarness struct {
	srv   *Server
	h     http.Handler
	fetch *cacheTestFetch
	now   time.Time
}

func newCacheHarness(t *testing.T) *cacheHarness {
	t.Helper()
	st := searchtest.Open(t)
	searchtest.Seed(t, st,
		searchtest.Spec{ID: 1, Name: "show one", Type: "HD1080p", Season: searchtest.I(1), Ep: searchtest.I(1), Forms: model.FormStandard},
		searchtest.Spec{ID: 2, Name: "show two", Type: "HD1080p", Season: searchtest.I(1), Ep: searchtest.I(2), Forms: model.FormStandard},
		searchtest.Spec{ID: 3, Name: "show three", Type: "HD1080p", Season: searchtest.I(1), Ep: searchtest.I(3), Forms: model.FormStandard},
		searchtest.Spec{ID: 4, Name: "show four", Type: "HD1080p", Season: searchtest.I(1), Ep: searchtest.I(4), Forms: model.FormStandard},
	)
	ft := &cacheTestFetch{body: map[int64][]byte{}}
	ch := &cacheHarness{fetch: ft, now: searchtest.Base.Add(24 * time.Hour)}
	srv := New(Config{
		APIKey:   "PLACEHOLDERKEY",
		CacheTTL: 10 * time.Minute,
		Now:      func() time.Time { return ch.now },
	}, Deps{
		Search: search.New(st, searchtest.Fold, searchtest.Renderer{}, nil, search.Options{
			TypeCategories: map[string]int{"HD1080p": search.CatHD},
		}),
		Releases: st,
		Fetch:    ft,
		Source:   cacheTestSource{},
	})
	ch.srv = srv
	ch.h = srv.Handler()
	return ch
}

func (c *cacheHarness) get(t *testing.T, id int64) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/download/%d?apikey=PLACEHOLDERKEY", id), nil))
	return rec
}

func TestDownloadCacheByteBudget(t *testing.T) {
	t.Run("evicts entries closest to expiry until new entry fits byte budget", func(t *testing.T) {
		h := newCacheHarness(t)
		h.srv.dl.maxBytes = 100
		h.fetch.body[1] = torrentOfSize(40, 'a')
		h.fetch.body[2] = torrentOfSize(40, 'b')
		h.fetch.body[3] = torrentOfSize(20, 'c')
		h.fetch.body[4] = torrentOfSize(50, 'd')

		for i, id := range []int64{1, 2, 3} {
			h.now = h.now.Add(time.Duration(i) * time.Minute)
			if rec := h.get(t, id); rec.Code != http.StatusOK {
				t.Fatalf("get(%d) = %d, want 200", id, rec.Code)
			}
		}
		if got := h.fetch.callCount(); got != 3 {
			t.Fatalf("calls = %d, want 3", got)
		}

		// Adding 50 bytes to 100 bytes cached must evict 1 (40 B) and 2 (40 B), leaving 3 (20 B) + 4 (50 B).
		h.now = h.now.Add(time.Minute)
		if rec := h.get(t, 4); rec.Code != http.StatusOK {
			t.Fatalf("get(4) = %d, want 200", rec.Code)
		}
		if h.srv.dl.cacheBytes != 70 {
			t.Fatalf("cacheBytes = %d, want 70", h.srv.dl.cacheBytes)
		}

		for _, id := range []int64{3, 4} {
			rec := h.get(t, id)
			if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), h.fetch.body[id]) {
				t.Fatalf("cached get(%d) = %d len=%d, want 200 len=%d", id, rec.Code, rec.Body.Len(), len(h.fetch.body[id]))
			}
		}
		if got := h.fetch.callCount(); got != 4 {
			t.Fatalf("calls after hitting 3 and 4 = %d, want 4", got)
		}

		if rec := h.get(t, 1); rec.Code != http.StatusOK {
			t.Fatalf("get(1) = %d, want 200", rec.Code)
		}
		if got := h.fetch.callCount(); got != 5 {
			t.Fatalf("calls after evicted 1 = %d, want 5", got)
		}
	})

	t.Run("purges expired entries before evicting live ones and accounts bytes on lookup expiry", func(t *testing.T) {
		h := newCacheHarness(t)
		h.srv.dl.maxBytes = 100
		h.fetch.body[1] = torrentOfSize(60, 'a')
		h.fetch.body[2] = torrentOfSize(40, 'b')
		h.fetch.body[3] = torrentOfSize(60, 'c')
		h.fetch.body[4] = torrentOfSize(40, 'd')

		if rec := h.get(t, 1); rec.Code != http.StatusOK {
			t.Fatalf("get(1) = %d", rec.Code)
		}
		h.now = h.now.Add(5 * time.Minute)
		if rec := h.get(t, 2); rec.Code != http.StatusOK {
			t.Fatalf("get(2) = %d", rec.Code)
		}

		// At +10m, entry 1 is expired while entry 2 has 5m remaining. Purging 1 leaves room for 3 without evicting 2.
		h.now = h.now.Add(5 * time.Minute)
		if rec := h.get(t, 3); rec.Code != http.StatusOK {
			t.Fatalf("get(3) = %d", rec.Code)
		}
		if h.srv.dl.cacheBytes != 100 {
			t.Fatalf("cacheBytes = %d, want 100", h.srv.dl.cacheBytes)
		}
		if rec := h.get(t, 2); rec.Code != http.StatusOK {
			t.Fatalf("get(2) = %d", rec.Code)
		}
		if got := h.fetch.callCount(); got != 3 {
			t.Fatalf("calls = %d, want 3 (entry 2 should still be cached)", got)
		}

		// Expire entry 2 via a failed lookup (put is not called), then confirm its 40 B were freed.
		h.now = h.now.Add(5 * time.Minute)
		h.fetch.class = tracker.ClassTransient
		if rec := h.get(t, 2); rec.Code != http.StatusBadGateway {
			t.Fatalf("expired lookup during transient error = %d, want 502", rec.Code)
		}
		if h.srv.dl.cacheBytes != 60 {
			t.Fatalf("cacheBytes after expired lookup = %d, want 60", h.srv.dl.cacheBytes)
		}
		h.fetch.class = tracker.ClassOK
		if rec := h.get(t, 4); rec.Code != http.StatusOK {
			t.Fatalf("get(4) = %d", rec.Code)
		}
		if h.srv.dl.cacheBytes != 100 {
			t.Fatalf("cacheBytes = %d, want 100", h.srv.dl.cacheBytes)
		}
		if rec := h.get(t, 3); rec.Code != http.StatusOK {
			t.Fatalf("get(3) = %d", rec.Code)
		}
		if got := h.fetch.callCount(); got != 5 {
			t.Fatalf("calls = %d, want 5 (entry 3 should remain cached)", got)
		}
	})

	t.Run("overwrite of an existing key adjusts byte accounting", func(t *testing.T) {
		h := newCacheHarness(t)
		h.srv.dl.maxBytes = 100
		b1 := torrentOfSize(60, 'a')
		b2 := torrentOfSize(40, 'b')
		h.fetch.body[1] = b1
		h.fetch.body[2] = b2

		if rec := h.get(t, 1); rec.Code != http.StatusOK {
			t.Fatalf("get(1) = %d", rec.Code)
		}
		h.now = h.now.Add(time.Minute)
		if rec := h.get(t, 2); rec.Code != http.StatusOK {
			t.Fatalf("get(2) = %d", rec.Code)
		}

		// Shrinking entry 1 must not evict entry 2 and must bring total bytes down.
		smaller := torrentOfSize(30, 'x')
		h.now = h.now.Add(time.Minute)
		h.srv.dl.put(1, smaller, "hash1b")
		if h.srv.dl.cacheBytes != 70 {
			t.Fatalf("cacheBytes after shrink = %d, want 70", h.srv.dl.cacheBytes)
		}
		if rec := h.get(t, 2); rec.Code != http.StatusOK || h.fetch.callCount() != 2 {
			t.Fatalf("entry 2 after shrink: code=%d calls=%d", rec.Code, h.fetch.callCount())
		}

		// Growing entry 1 beyond remaining room must evict entry 2.
		larger := torrentOfSize(70, 'y')
		h.now = h.now.Add(time.Minute)
		h.srv.dl.put(1, larger, "hash1c")
		if h.srv.dl.cacheBytes != 70 {
			t.Fatalf("cacheBytes after grow = %d, want 70", h.srv.dl.cacheBytes)
		}
		if rec := h.get(t, 1); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), larger) || h.fetch.callCount() != 2 {
			t.Fatalf("entry 1 after grow: code=%d len=%d calls=%d", rec.Code, rec.Body.Len(), h.fetch.callCount())
		}
		if rec := h.get(t, 2); rec.Code != http.StatusOK || h.fetch.callCount() != 3 {
			t.Fatalf("entry 2 should have been evicted: code=%d calls=%d", rec.Code, h.fetch.callCount())
		}
	})

	t.Run("oversized entry is served without caching or wiping existing entries", func(t *testing.T) {
		h := newCacheHarness(t)
		h.srv.dl.maxBytes = 100
		h.fetch.body[1] = torrentOfSize(60, 'a')
		h.fetch.body[2] = torrentOfSize(120, 'b')
		h.fetch.body[3] = torrentOfSize(100, 'c')

		if rec := h.get(t, 1); rec.Code != http.StatusOK {
			t.Fatalf("get(1) = %d", rec.Code)
		}
		rec := h.get(t, 2)
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), h.fetch.body[2]) {
			t.Fatalf("oversized get(2) = %d len=%d, want 200 len=120", rec.Code, rec.Body.Len())
		}
		if h.srv.dl.cacheBytes != 60 {
			t.Fatalf("cacheBytes = %d, want 60", h.srv.dl.cacheBytes)
		}
		if rec := h.get(t, 1); rec.Code != http.StatusOK || h.fetch.callCount() != 2 {
			t.Fatalf("entry 1 should remain cached: code=%d calls=%d", rec.Code, h.fetch.callCount())
		}
		if rec := h.get(t, 2); rec.Code != http.StatusOK || h.fetch.callCount() != 3 {
			t.Fatalf("oversized entry 2 should not be cached: code=%d calls=%d", rec.Code, h.fetch.callCount())
		}

		// An entry equal to the budget is cached and evicts existing entries to fit.
		if rec := h.get(t, 3); rec.Code != http.StatusOK {
			t.Fatalf("get(3) = %d", rec.Code)
		}
		if h.srv.dl.cacheBytes != 100 {
			t.Fatalf("cacheBytes = %d, want 100", h.srv.dl.cacheBytes)
		}
		if rec := h.get(t, 3); rec.Code != http.StatusOK || h.fetch.callCount() != 4 {
			t.Fatalf("exact-budget entry 3 should be cached: code=%d calls=%d", rec.Code, h.fetch.callCount())
		}
	})

	t.Run("entry cap still applies within byte budget", func(t *testing.T) {
		h := newCacheHarness(t)
		h.srv.dl.maxEntries = 2
		h.srv.dl.maxBytes = 1000
		h.fetch.body[1] = torrentOfSize(20, 'a')
		h.fetch.body[2] = torrentOfSize(20, 'b')
		h.fetch.body[3] = torrentOfSize(20, 'c')

		for i, id := range []int64{1, 2, 3} {
			h.now = h.now.Add(time.Duration(i) * time.Minute)
			if rec := h.get(t, id); rec.Code != http.StatusOK {
				t.Fatalf("get(%d) = %d", id, rec.Code)
			}
		}
		if h.srv.dl.cacheBytes != 40 {
			t.Fatalf("cacheBytes = %d, want 40", h.srv.dl.cacheBytes)
		}
		for _, id := range []int64{2, 3} {
			if rec := h.get(t, id); rec.Code != http.StatusOK {
				t.Fatalf("get(%d) = %d", id, rec.Code)
			}
		}
		if got := h.fetch.callCount(); got != 3 {
			t.Fatalf("calls = %d, want 3", got)
		}
		if rec := h.get(t, 1); rec.Code != http.StatusOK || h.fetch.callCount() != 4 {
			t.Fatalf("entry 1 should have been evicted: code=%d calls=%d", rec.Code, h.fetch.callCount())
		}
	})

	t.Run("normal torrent is served from cache on second request with default limits", func(t *testing.T) {
		h := newCacheHarness(t)
		h.fetch.body[1] = torrentOfSize(64, 'a')

		first := h.get(t, 1)
		second := h.get(t, 1)
		if first.Code != http.StatusOK || second.Code != http.StatusOK {
			t.Fatalf("codes = %d, %d", first.Code, second.Code)
		}
		if !bytes.Equal(first.Body.Bytes(), h.fetch.body[1]) || !bytes.Equal(second.Body.Bytes(), h.fetch.body[1]) {
			t.Fatalf("unexpected body mismatch")
		}
		if got := h.fetch.callCount(); got != 1 {
			t.Fatalf("calls = %d, want 1", got)
		}
	})
}

type shutdownTestSource struct {
	baseURL string
}

func (s shutdownTestSource) DownloadURL(id int64) string {
	return fmt.Sprintf("%s/torrent/download/%d.PLACEHOLDERKEY", s.baseURL, id)
}

func (shutdownTestSource) ValidateTorrent(b []byte) (string, error) {
	return cacheTestSource{}.ValidateTorrent(b)
}

func TestDownloadRetryAfterMatchesGate(t *testing.T) {
	start := searchtest.Base.Add(24 * time.Hour)
	for _, tc := range []struct {
		name, retryAfter string
		challenge        bool
	}{
		{name: "zero", retryAfter: "0"},
		{name: "huge", retryAfter: "9223372036854775807"},
		{name: "HTTP date", retryAfter: start.Add(10 * time.Second).Format(http.TimeFormat)},
		{name: "challenge", retryAfter: "7200", challenge: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st := searchtest.Open(t)
			searchtest.Seed(t, st, searchtest.Spec{ID: 1, Name: "show one", Type: "HD1080p", Season: searchtest.I(1), Ep: searchtest.I(1), Forms: model.FormStandard})
			clk := testutil.NewFakeClock(start)
			gate, err := ratelimit.New(ctx, 10*time.Second, clk, st, "fp", ratelimit.WithRand(func() float64 { return 0 }))
			if err != nil {
				t.Fatal(err)
			}
			var hits atomic.Int32
			site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.Header().Set("Retry-After", tc.retryAfter)
				if tc.challenge {
					w.Header().Set("Server", "cloudflare")
					w.Header().Set("Cf-Mitigated", "challenge")
				}
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			t.Cleanup(site.Close)
			h := New(Config{APIKey: "PLACEHOLDERKEY", Now: clk.Now}, Deps{
				Releases: st,
				Fetch:    tracker.NewClient(gate, tracker.Options{Clock: clk}),
				Source:   shutdownTestSource{baseURL: site.URL},
			}).Handler()
			download := func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/download/1?apikey=PLACEHOLDERKEY", nil))
				return rec
			}
			first := download()
			state, err := st.LoadGate(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !state.BlockedUntil.After(start.Add(2 * time.Second)) {
				t.Fatalf("gate did not persist a block: %+v", state)
			}
			check := func(which string, rec *httptest.ResponseRecorder) {
				want := fmt.Sprint(int64(state.BlockedUntil.Sub(clk.Now()) / time.Second))
				if got := rec.Header().Get("Retry-After"); rec.Code != http.StatusTooManyRequests || got != want {
					t.Errorf("%s download: status %d, Retry-After %q; want 429 and gate delay %q", which, rec.Code, got, want)
				}
			}
			check("first", first)
			clk.Advance(2 * time.Second)
			check("second", download())
			if got := hits.Load(); got != 1 {
				t.Errorf("tracker requests = %d, want 1", got)
			}
		})
	}
}

func TestDownloadShutdown(t *testing.T) {
	setup := func(t *testing.T, grace time.Duration, handler http.HandlerFunc) (*Server, *store.Store, *testutil.FakeClock, func()) {
		t.Helper()
		st := searchtest.Open(t)
		searchtest.Seed(t, st,
			searchtest.Spec{ID: 1, Name: "show one", Type: "HD1080p", Season: searchtest.I(1), Ep: searchtest.I(1), Forms: model.FormStandard},
			searchtest.Spec{ID: 2, Name: "show two", Type: "HD1080p", Season: searchtest.I(1), Ep: searchtest.I(2), Forms: model.FormStandard},
		)
		clk := testutil.NewFakeClock(searchtest.Base.Add(24 * time.Hour))
		gate, err := ratelimit.New(context.Background(), 10*time.Second, clk, st, "fp", ratelimit.WithRand(func() float64 { return 0 }))
		if err != nil {
			t.Fatal(err)
		}
		trackerSrv := httptest.NewServer(handler)
		client := tracker.NewClient(gate, tracker.Options{
			UserAgent:    "test-agent/1",
			FetchTimeout: 5 * time.Second,
			Clock:        clk,
		})
		srv := New(Config{
			APIKey:        "PLACEHOLDERKEY",
			WaitMax:       70 * time.Second,
			ShutdownGrace: grace,
			Now:           clk.Now,
		}, Deps{
			Search: search.New(st, searchtest.Fold, searchtest.Renderer{}, nil, search.Options{
				TypeCategories: map[string]int{"HD1080p": search.CatHD},
			}),
			Releases: st,
			Fetch:    client,
			Source:   shutdownTestSource{baseURL: trackerSrv.URL},
		})
		return srv, st, clk, trackerSrv.Close
	}

	t.Run("AC1 in-flight fetch whose client disconnected completes inside grace and records infohash", func(t *testing.T) {
		inflight, release := make(chan struct{}), make(chan struct{})
		srv, st, _, stopTracker := setup(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
			close(inflight)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(torrentOfSize(32, 'a'))
		})
		defer stopTracker()

		reqCtx, reqCancel := context.WithCancel(context.Background())
		reqDone := make(chan struct{})
		go func() {
			defer close(reqDone)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/download/1?apikey=PLACEHOLDERKEY", nil).WithContext(reqCtx)
			srv.Handler().ServeHTTP(rec, req)
		}()
		<-inflight
		reqCancel()
		<-reqDone

		shutdownDone := make(chan error, 1)
		go func() { shutdownDone <- srv.Shutdown(context.Background()) }()

		select {
		case err := <-shutdownDone:
			t.Fatalf("Shutdown returned before in-flight fetch finished: %v", err)
		case <-time.After(30 * time.Millisecond):
		}

		close(release)
		if err := <-shutdownDone; err != nil {
			t.Fatalf("Shutdown = %v, want nil", err)
		}
		hit, err := st.Get(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		if hit.Release.Infohash == nil {
			t.Fatal("infohash was not recorded before Shutdown returned")
		}
	})

	t.Run("AC2 fetch waiting at gate is abandoned at shutdown and sends nothing while in-flight completes", func(t *testing.T) {
		inflight1, release1 := make(chan struct{}), make(chan struct{})
		var req1Hits, req2Hits atomic.Int32
		srv, st, clk, stopTracker := setup(t, 5*time.Second, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/torrent/download/1.PLACEHOLDERKEY":
				req1Hits.Add(1)
				close(inflight1)
				select {
				case <-release1:
				case <-r.Context().Done():
					return
				}
				_, _ = w.Write(torrentOfSize(32, 'a'))
			case "/torrent/download/2.PLACEHOLDERKEY":
				req2Hits.Add(1)
				_, _ = w.Write(torrentOfSize(32, 'b'))
			}
		})
		defer stopTracker()

		done1 := make(chan int, 1)
		go func() {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/download/1?apikey=PLACEHOLDERKEY", nil)
			srv.Handler().ServeHTTP(rec, req)
			done1 <- rec.Code
		}()
		<-inflight1

		// Second request must queue behind the 10s gate gap.
		done2 := make(chan int, 1)
		go func() {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/download/2?apikey=PLACEHOLDERKEY", nil)
			srv.Handler().ServeHTTP(rec, req)
			done2 <- rec.Code
		}()
		clk.WaitForWaiters(t, 1)

		shutdownDone := make(chan error, 1)
		go func() { shutdownDone <- srv.Shutdown(context.Background()) }()

		// Request 2 should abort immediately without waiting for the 10s gate timer.
		select {
		case code := <-done2:
			if code == http.StatusOK {
				t.Fatalf("gate-queued request returned 200 during shutdown")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("gate-queued request did not abort on shutdown")
		}

		// Even if clock advances past minGap now, request 2 must never send.
		clk.Advance(15 * time.Second)
		close(release1)
		if code := <-done1; code != http.StatusOK {
			t.Fatalf("in-flight request code = %d, want 200", code)
		}
		if err := <-shutdownDone; err != nil {
			t.Fatalf("Shutdown = %v, want nil", err)
		}
		if req1Hits.Load() != 1 {
			t.Fatalf("req1Hits = %d, want 1", req1Hits.Load())
		}
		if req2Hits.Load() != 0 {
			t.Fatalf("req2Hits = %d, want 0 (gate waiter sent after shutdown)", req2Hits.Load())
		}
		hit, err := st.Get(context.Background(), 1)
		if err != nil || hit.Release.Infohash == nil {
			t.Fatalf("in-flight infohash not recorded: hit=%+v err=%v", hit.Release, err)
		}
	})

	t.Run("AC3 hung fetch is cancelled when shutdown grace expires", func(t *testing.T) {
		inflight, aborted := make(chan struct{}), make(chan struct{})
		srv, _, _, stopTracker := setup(t, 80*time.Millisecond, func(w http.ResponseWriter, r *http.Request) {
			close(inflight)
			<-r.Context().Done()
			close(aborted)
		})
		defer stopTracker()

		reqCtx, reqCancel := context.WithCancel(context.Background())
		reqDone := make(chan struct{})
		go func() {
			defer close(reqDone)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/download/1?apikey=PLACEHOLDERKEY", nil).WithContext(reqCtx)
			srv.Handler().ServeHTTP(rec, req)
		}()
		<-inflight
		reqCancel()
		<-reqDone

		start := time.Now()
		err := srv.Shutdown(context.Background())
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("Shutdown = nil, want deadline error for hung fetch")
		}
		if elapsed > 2*time.Second {
			t.Fatalf("Shutdown took %v, exceeded grace", elapsed)
		}
		select {
		case <-aborted:
		case <-time.After(2 * time.Second):
			t.Fatal("hung tracker request was not cancelled when grace expired")
		}
	})
}
