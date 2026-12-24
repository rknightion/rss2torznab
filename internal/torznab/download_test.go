package torznab

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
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
