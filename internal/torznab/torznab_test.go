package torznab_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/health"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/torznab"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

const apiKey = "PLACEHOLDERKEY"

var (
	now    = searchtest.Base.Add(24 * time.Hour)
	I      = searchtest.I
	std    = model.FormStandard
	daily  = model.FormDaily
	valid  = []byte("d8:announce3:urle")
	hash40 = "0123456789abcdef0123456789abcdef01234567"
)

type fakeSource struct{}

func (fakeSource) DownloadURL(id int64) string {
	return fmt.Sprintf("https://tracker.example.invalid/torrent/download/%d.PLACEHOLDERKEY", id)
}

func (fakeSource) ValidateTorrent(b []byte) (string, error) {
	if !bytes.HasPrefix(b, []byte("d8:")) {
		return "", fmt.Errorf("not a torrent")
	}
	return hash40, nil
}

type fakeFetch struct {
	mu      sync.Mutex
	calls   int
	urls    []string
	resp    tracker.Response
	err     error
	block   chan struct{} // when set, Do waits for it to be closed
	started chan struct{} // closed on the first call
	done    chan struct{} // closed when the first call returns
	ctxErr  error         // the context's error when the first call returned
	maxWait time.Duration
	purpose tracker.Purpose
	hasDL   bool
	dlLeft  time.Duration
}

func (f *fakeFetch) Do(ctx context.Context, p tracker.Purpose, url string, maxWait time.Duration, accept func([]byte) error) (tracker.Response, error) {
	f.mu.Lock()
	f.calls++
	first := f.calls == 1
	f.urls = append(f.urls, url)
	f.maxWait, f.purpose = maxWait, p
	if dl, ok := ctx.Deadline(); ok {
		f.hasDL, f.dlLeft = true, time.Until(dl)
	}
	if first && f.started != nil {
		close(f.started)
	}
	f.mu.Unlock()
	if f.block != nil {
		<-f.block
	}
	defer func() {
		if first && f.done != nil {
			f.mu.Lock()
			f.ctxErr = ctx.Err()
			f.mu.Unlock()
			close(f.done)
		}
	}()
	if f.err != nil {
		return tracker.Response{}, f.err
	}
	r := f.resp
	if r.Class == tracker.ClassOK && accept != nil {
		if err := accept(r.Body); err != nil {
			r.Class = tracker.ClassBlockPage
		}
	}
	return r, nil
}

func (f *fakeFetch) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type harness struct {
	st    *store.Store
	fetch *fakeFetch
	h     http.Handler
}

func newHarness(t *testing.T, withCatalogue bool, specs ...searchtest.Spec) *harness {
	t.Helper()
	st := searchtest.Open(t)
	if specs == nil {
		specs = defaultSpecs()
	}
	searchtest.Seed(t, st, specs...)
	if err := st.SetInfohash(context.Background(), 1, hash40); err != nil {
		t.Fatal(err)
	}
	var cat search.Catalogue
	if withCatalogue {
		cat = searchtest.Catalogue{}
	}
	ft := &fakeFetch{resp: tracker.Response{Status: 200, Class: tracker.ClassOK, Body: valid}}
	srv := torznab.New(torznab.Config{
		APIKey: apiKey, PublicURL: "http://rss2torznab:8080/", Seeders: 5, Peers: 6, WaitMax: 70 * time.Second,
		SiteBaseURL: "https://tracker.example.invalid", HasCatalogue: withCatalogue, Now: func() time.Time { return now },
	}, torznab.Deps{
		Search:   search.New(st, searchtest.Fold, searchtest.Renderer{}, cat, search.Options{ExcludeTypes: []string{"Radio"}, TypeCategories: testTypes}),
		Releases: st, Fetch: ft, Source: fakeSource{},
		Health: &health.Checker{Store: st, Feeds: st, FeedNames: []string{"latest"}, Gate: st, Now: func() time.Time { return now }},
	})
	return &harness{st: st, fetch: ft, h: srv.Handler()}
}

func defaultSpecs() []searchtest.Spec {
	yes, no := true, false
	return []searchtest.Spec{
		{ID: 1, Name: "alpha show", Type: "HD1080p", Season: I(1), Ep: I(2), Forms: std, TVDB: 77},
		{ID: 2, Name: "beta daily", Type: "HD720p", Season: I(3), Ep: I(4), Air: "2026-11-29", Forms: std | daily},
		{ID: 3, Name: "gamma show", Type: "SD", Season: I(1), Ep: I(1), Forms: std,
			Snap: &model.Snapshot{Seeders: 12, Leechers: 3, ObservedAt: now.Add(-10 * 24 * time.Hour)}},
		{ID: 4, Name: "delta show", Type: "HD2160p", Season: I(1), Ep: I(1), Forms: std,
			Snap: &model.Snapshot{Seeders: 40, Leechers: 4, ObservedAt: now.Add(-60 * 24 * time.Hour)}},
		{ID: 5, Name: "free show", Type: "HD1080p", Season: I(1), Ep: I(1), Forms: std, Freeleech: &yes, DoubleUpload: &no},
		{ID: 6, Name: "radio show", Type: "Radio", Season: I(1), Ep: I(1), Forms: std},
		{ID: 7, Name: "some film", Type: "Movies HD", Year: I(2020), Forms: model.FormOneOff},
	}
}

func (h *harness) get(path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func api(q string) string { return "/api?apikey=" + apiKey + "&" + q }

type attr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type item struct {
	Title     string `xml:"title"`
	GUID      string `xml:"guid"`
	PubDate   string `xml:"pubDate"`
	Comments  string `xml:"comments"`
	Size      int64  `xml:"size"`
	Enclosure struct {
		URL    string `xml:"url,attr"`
		Length string `xml:"length,attr"`
		Type   string `xml:"type,attr"`
	} `xml:"enclosure"`
	Attrs []attr `xml:"attr"`
}

func (i item) attrs(name string) []string {
	var out []string
	for _, a := range i.Attrs {
		if a.Name == name {
			out = append(out, a.Value)
		}
	}
	return out
}

func (i item) attr(t *testing.T, name string) string {
	t.Helper()
	v := i.attrs(name)
	if len(v) != 1 {
		t.Fatalf("item %q: attr %s has %d values", i.Title, name, len(v))
	}
	return v[0]
}

type rss struct {
	XMLName xml.Name   `xml:"rss"`
	Attrs   []xml.Attr `xml:",any,attr"`
	Channel struct {
		Response struct {
			Offset *int `xml:"offset,attr"`
			Total  *int `xml:"total,attr"`
		} `xml:"response"`
		Items []item `xml:"item"`
	} `xml:"channel"`
}

// decode parses with encoding/xml's strict mode and fails on any trailing garbage.
func decode(t *testing.T, body []byte, v any) {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(body))
	d.Strict = true
	if err := d.Decode(v); err != nil {
		t.Fatalf("strict XML decode: %v\n%s", err, body)
	}
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatalf("trailing XML: %v", err)
		}
		if _, ok := tok.(xml.CharData); ok && len(bytes.TrimSpace(tok.(xml.CharData))) == 0 {
			continue
		}
		if _, ok := tok.(xml.ProcInst); ok {
			continue
		}
		t.Fatalf("trailing XML token %T", tok)
	}
}

func results(t *testing.T, rec *httptest.ResponseRecorder) rss {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/rss+xml") {
		t.Fatalf("content type %q", ct)
	}
	var r rss
	decode(t, rec.Body.Bytes(), &r)
	return r
}

type capsDoc struct {
	XMLName xml.Name `xml:"caps"`
	Limits  struct {
		Max     int `xml:"max,attr"`
		Default int `xml:"default,attr"`
	} `xml:"limits"`
	Searching struct {
		Modes []struct {
			XMLName         xml.Name
			Available       string `xml:"available,attr"`
			SupportedParams string `xml:"supportedParams,attr"`
		} `xml:",any"`
	} `xml:"searching"`
	Categories struct {
		Cats []struct {
			ID   int    `xml:"id,attr"`
			Name string `xml:"name,attr"`
			Subs []struct {
				ID   int    `xml:"id,attr"`
				Name string `xml:"name,attr"`
			} `xml:"subcat"`
		} `xml:"category"`
	} `xml:"categories"`
}

func TestCaps(t *testing.T) {
	for _, withCat := range []bool{false, true} {
		t.Run(fmt.Sprintf("catalogue=%v", withCat), func(t *testing.T) {
			h := newHarness(t, withCat)
			rec := h.get(api("t=caps"))
			if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "xml") {
				t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
			}
			var c capsDoc
			decode(t, rec.Body.Bytes(), &c)
			if c.Limits.Max != 100 || c.Limits.Default != 100 {
				t.Fatalf("limits %+v", c.Limits)
			}
			modes := map[string]string{}
			for _, m := range c.Searching.Modes {
				if m.Available != "yes" {
					t.Errorf("%s available=%q", m.XMLName.Local, m.Available)
				}
				if m.SupportedParams != strings.ToLower(m.SupportedParams) || strings.Contains(m.SupportedParams, " ") {
					t.Errorf("%s supportedParams %q", m.XMLName.Local, m.SupportedParams)
				}
				modes[m.XMLName.Local] = m.SupportedParams
			}
			if modes["search"] != "q" {
				t.Errorf("search params %q", modes["search"])
			}
			wantTV := "q,season,ep"
			if withCat {
				wantTV += ",tvdbid"
			}
			if modes["tv-search"] != wantTV {
				t.Errorf("tv-search params %q, want %q", modes["tv-search"], wantTV)
			}
			if len(modes) != 2 {
				t.Errorf("modes %v: no movie, audio or book search", modes)
			}
			var ids []int
			names := map[string]bool{}
			for _, cat := range c.Categories.Cats {
				ids = append(ids, cat.ID)
				names[cat.Name] = true
				for _, s := range cat.Subs {
					ids = append(ids, s.ID)
					names[s.Name] = true
				}
			}
			slices.Sort(ids)
			if !slices.Equal(ids, []int{5000, 5030, 5040, 5045}) {
				t.Errorf("category ids %v", ids)
			}
			for _, bad := range []string{"Movies", "Audio", "Other", "XXX", "Books", "PC", "Console"} {
				for n := range names {
					if strings.HasPrefix(n, bad) {
						t.Errorf("category %q", n)
					}
				}
			}
		})
	}
}

func TestIndexerTestRequestsReturnItems(t *testing.T) {
	h := newHarness(t, false)
	for _, q := range []string{
		"t=search&extended=1",
		"t=tvsearch&cat=5030,5040&extended=1&offset=0&limit=100",
	} {
		r := results(t, h.get(api(q)))
		if len(r.Channel.Items) == 0 {
			t.Fatalf("%s: no items", q)
		}
		for _, ns := range []string{"torznab", "newznab"} {
			if !slices.ContainsFunc(r.Attrs, func(a xml.Attr) bool { return a.Name.Space == "xmlns" && a.Name.Local == ns }) {
				t.Errorf("%s: namespace %s not declared on rss: %v", q, ns, r.Attrs)
			}
		}
		if r.Channel.Response.Offset == nil || r.Channel.Response.Total == nil || *r.Channel.Response.Offset != 0 || *r.Channel.Response.Total != len(r.Channel.Items) {
			t.Errorf("%s: newznab:response %+v for %d items", q, r.Channel.Response, len(r.Channel.Items))
		}
		for _, it := range r.Channel.Items {
			if _, err := time.Parse(time.RFC1123Z, it.PubDate); err != nil {
				t.Errorf("pubDate %q: %v", it.PubDate, err)
			}
			if it.Enclosure.Type != "application/x-bittorrent" || it.Enclosure.URL == "" {
				t.Errorf("enclosure %+v", it.Enclosure)
			}
			if cat := it.attr(t, "category"); !slices.Contains([]string{"5030", "5040", "5045"}, cat) {
				t.Errorf("category %s", cat)
			}
			if _, err := strconv.Atoi(it.attr(t, "seeders")); err != nil {
				t.Errorf("seeders: %v", err)
			}
			if it.attr(t, "size") != strconv.FormatInt(it.Size, 10) || it.Enclosure.Length != strconv.FormatInt(it.Size, 10) || it.Size != 1<<30 {
				t.Errorf("size %d attr %v length %s", it.Size, it.attrs("size"), it.Enclosure.Length)
			}
		}
	}
}

func TestCategoryFilterAndExcludedTypes(t *testing.T) {
	h := newHarness(t, false)
	r := results(t, h.get(api("t=search&cat=5040")))
	var got []string
	for _, it := range r.Channel.Items {
		if it.attr(t, "category") != "5040" {
			t.Errorf("%q has category %s", it.Title, it.attr(t, "category"))
		}
		got = append(got, it.GUID)
	}
	if !slices.Equal(got, []string{"rss2torznab-5", "rss2torznab-2", "rss2torznab-2-daily", "rss2torznab-1"}) {
		t.Fatalf("cat=5040: %v", got)
	}
	all := results(t, h.get(api("t=search")))
	if len(all.Channel.Items) != 6 {
		t.Fatalf("radio, movies or both served: %d items", len(all.Channel.Items))
	}
	for _, it := range all.Channel.Items {
		if strings.Contains(it.Title, "Radio") || strings.Contains(it.Title, "Film") {
			t.Errorf("served %q", it.Title)
		}
	}
	if n := len(results(t, h.get(api("t=search&cat=5000"))).Channel.Items); n != 6 {
		t.Fatalf("cat=5000: %d", n)
	}
	if n := len(results(t, h.get(api("t=search&cat=2000"))).Channel.Items); n != 0 {
		t.Fatalf("cat=2000: %d", n)
	}
}

func TestTwinsHaveDistinctGuidsAndEnclosures(t *testing.T) {
	h := newHarness(t, false)
	r := results(t, h.get(api("t=tvsearch&limit=100")))
	byGUID := map[string]item{}
	for _, it := range r.Channel.Items {
		if _, dup := byGUID[it.GUID]; dup {
			t.Fatalf("duplicate guid %s", it.GUID)
		}
		byGUID[it.GUID] = it
	}
	a, b := byGUID["rss2torznab-2"], byGUID["rss2torznab-2-daily"]
	if a.Title == "" || b.Title == "" || a.Title == b.Title || a.Enclosure.URL == b.Enclosure.URL {
		t.Fatalf("twins: %+v %+v", a, b)
	}
	want := func(form string) string {
		return "http://rss2torznab:8080/download/2?apikey=" + apiKey + "&form=" + form
	}
	if a.Enclosure.URL != want("standard") || b.Enclosure.URL != want("daily") {
		t.Fatalf("enclosures %s %s", a.Enclosure.URL, b.Enclosure.URL)
	}
	if !strings.Contains(b.Title, "2026.11.29") || !strings.Contains(a.Title, "S03E04") {
		t.Fatalf("titles %q %q", a.Title, b.Title)
	}
	if a.Comments != "https://tracker.example.invalid/torrents/2" {
		t.Fatalf("comments %q", a.Comments)
	}
}

func TestSearchCommentsURL(t *testing.T) {
	const canonical = "https://tracker.example.invalid/torrents/1"
	const sameSite = canonical + "?view=full&tab=files"
	h := newHarness(t, false, searchtest.Spec{ID: 1, Name: "alpha show", Season: I(1), Ep: I(2), Forms: std})
	ctx := context.Background()
	hit, err := h.st.Get(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, link, want string }{
		{"other host", "https://other.example.invalid/torrents/1", canonical},
		{"other scheme", "javascript:", canonical},
		{"site link", sameSite, sameSite},
	} {
		t.Run(tt.name, func(t *testing.T) {
			release := hit.Release
			release.InfoURL = tt.link
			if _, err := h.st.UpsertFeedItems(ctx, []model.Release{release}, func(model.Release) model.Keys { return hit.Keys }); err != nil {
				t.Fatal(err)
			}
			items := results(t, h.get(api("t=search"))).Channel.Items
			if len(items) != 1 {
				t.Fatalf("search returned %d items, want 1", len(items))
			}
			if got := items[0].Comments; got != tt.want {
				t.Errorf("XML comments link = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestItemAttributes(t *testing.T) {
	h := newHarness(t, false)
	r := results(t, h.get(api("t=search")))
	by := map[string]item{}
	for _, it := range r.Channel.Items {
		by[it.GUID] = it
	}
	one := by["rss2torznab-1"]
	if one.attr(t, "infohash") != hash40 || one.attr(t, "tvdbid") != "77" {
		t.Errorf("infohash %v tvdbid %v", one.attrs("infohash"), one.attrs("tvdbid"))
	}
	if one.attr(t, "seeders") != "5" || one.attr(t, "peers") != "6" {
		t.Errorf("config seeders/peers %v %v", one.attrs("seeders"), one.attrs("peers"))
	}
	for _, n := range []string{"downloadvolumefactor", "uploadvolumefactor"} {
		if v := one.attrs(n); len(v) != 0 {
			t.Errorf("untrusted flags gave %s=%v", n, v)
		}
	}
	if v := by["rss2torznab-2"].attrs("infohash"); len(v) != 0 {
		t.Errorf("unknown infohash served: %v", v)
	}
	if v := by["rss2torznab-2"].attrs("tvdbid"); len(v) != 0 {
		t.Errorf("unknown tvdbid served: %v", v)
	}
	// A snapshot observed 10 days ago is used (peers are seeders plus leechers); one 60 days old is not.
	if s := by["rss2torznab-3"]; s.attr(t, "seeders") != "12" || s.attr(t, "peers") != "15" {
		t.Errorf("recent snapshot: %v %v", s.attrs("seeders"), s.attrs("peers"))
	}
	if s := by["rss2torznab-4"]; s.attr(t, "seeders") != "5" || s.attr(t, "peers") != "6" {
		t.Errorf("stale snapshot: %v %v", s.attrs("seeders"), s.attrs("peers"))
	}
	free := by["rss2torznab-5"]
	if free.attr(t, "downloadvolumefactor") != "0" || free.attr(t, "uploadvolumefactor") != "1" {
		t.Errorf("trusted flags: %v %v", free.attrs("downloadvolumefactor"), free.attrs("uploadvolumefactor"))
	}
}

func TestPagingResponse(t *testing.T) {
	h := newHarness(t, false)
	r := results(t, h.get(api("t=search&offset=2&limit=2")))
	if len(r.Channel.Items) != 2 || *r.Channel.Response.Offset != 2 || *r.Channel.Response.Total != 6 {
		t.Fatalf("%d items, %+v", len(r.Channel.Items), r.Channel.Response)
	}
	r = results(t, h.get(api("t=search&offset=6")))
	if len(r.Channel.Items) != 0 || *r.Channel.Response.Total != 6 {
		t.Fatalf("%d items, %+v", len(r.Channel.Items), r.Channel.Response)
	}
}

type errDoc struct {
	XMLName     xml.Name `xml:"error"`
	Code        int      `xml:"code,attr"`
	Description string   `xml:"description,attr"`
}

func TestErrors(t *testing.T) {
	h := newHarness(t, false)
	for _, c := range []struct {
		name, path string
		code       int
	}{
		{"wrong key", "/api?apikey=wrong&t=search", 100},
		{"wrong key same length", "/api?apikey=" + strings.Repeat("X", len(apiKey)) + "&t=search", 100},
		{"wrong key longer", "/api?apikey=" + apiKey + "extra&t=search", 100},
		{"wrong key on caps", "/api?apikey=wrong&t=caps", 100},
		{"no key", "/api?t=search", 100},
		{"empty key", "/api?apikey=&t=caps", 100},
		{"missing t", api(""), 200},
		{"unknown t", api("t=nonsense"), 202},
		{"movie search", api("t=movie&imdbid=1"), 202},
		{"bad offset", api("t=search&offset=x"), 201},
		{"negative offset", api("t=search&offset=-1"), 201},
		{"bad limit", api("t=search&limit=abc"), 201},
		{"bad season", api("t=tvsearch&season=abc"), 201},
		{"bad ep", api("t=tvsearch&season=1&ep=x"), 201},
		{"bad tvdbid", api("t=tvsearch&tvdbid=x"), 201},
		{"q over 512 bytes", api("t=search&q=" + strings.Repeat("a", 513)), 201},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := h.get(c.path)
			if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/xml") {
				t.Fatalf("status %d type %q", rec.Code, rec.Header().Get("Content-Type"))
			}
			var e errDoc
			decode(t, rec.Body.Bytes(), &e)
			if e.Code != c.code || e.Description == "" {
				t.Fatalf("%+v", e)
			}
			if strings.Contains(rec.Body.String(), apiKey) {
				t.Fatal("error body leaks the key")
			}
		})
	}
}

func TestTVDBAndSeasonParametersReachSearch(t *testing.T) {
	h := newHarness(t, true)
	r := results(t, h.get(api("t=tvsearch&tvdbid=77&season=1&ep=2")))
	if len(r.Channel.Items) != 1 || r.Channel.Items[0].GUID != "rss2torznab-1" {
		t.Fatalf("%+v", r.Channel.Items)
	}
	r = results(t, h.get(api("t=tvsearch&q=beta&season=2026&ep=11/29")))
	if len(r.Channel.Items) != 1 || r.Channel.Items[0].GUID != "rss2torznab-2-daily" {
		t.Fatalf("%+v", r.Channel.Items)
	}
}

func TestDownload(t *testing.T) {
	dl := func(id int64) string {
		return fmt.Sprintf("/download/%d?apikey=%s&form=standard", id, url.QueryEscape(apiKey))
	}
	t.Run("serves a validated torrent, records the infohash and caches it", func(t *testing.T) {
		h := newHarness(t, false)
		rec := h.get(dl(2))
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/x-bittorrent" || !bytes.Equal(rec.Body.Bytes(), valid) {
			t.Fatalf("%d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
		}
		hit, err := h.st.Get(context.Background(), 2)
		if err != nil || hit.Release.Infohash == nil || *hit.Release.Infohash != hash40 {
			t.Fatalf("infohash %v %v", hit.Release.Infohash, err)
		}
		if h.fetch.purpose != tracker.PurposeDownload || h.fetch.maxWait != 70*time.Second {
			t.Fatalf("purpose %v maxWait %v", h.fetch.purpose, h.fetch.maxWait)
		}
		if !h.fetch.hasDL || h.fetch.dlLeft > 90*time.Second || h.fetch.dlLeft < 80*time.Second {
			t.Fatalf("fetch deadline %v %v", h.fetch.hasDL, h.fetch.dlLeft)
		}
		if h.fetch.urls[0] != "https://tracker.example.invalid/torrent/download/2.PLACEHOLDERKEY" {
			t.Fatalf("url %s", h.fetch.urls[0])
		}
		for _, f := range []string{"standard", "daily"} {
			if rec := h.get("/download/2?apikey=" + url.QueryEscape(apiKey) + "&form=" + f); rec.Code != 200 {
				t.Fatalf("repeat %s: %d", f, rec.Code)
			}
		}
		if n := h.fetch.callCount(); n != 1 {
			t.Fatalf("%d site fetches, want 1 (cached)", n)
		}
	})
	t.Run("wrong key and bad ids never reach the site", func(t *testing.T) {
		h := newHarness(t, false)
		for path, want := range map[string]int{
			"/download/2?apikey=wrong": 401, "/download/2": 401,
			"/download/999?apikey=" + apiKey: 404, "/download/x?apikey=" + apiKey: 404, "/download/-1?apikey=" + apiKey: 404,
		} {
			if rec := h.get(path); rec.Code != want {
				t.Errorf("%s: %d, want %d", path, rec.Code, want)
			}
		}
		if h.fetch.callCount() != 0 {
			t.Fatal("site contacted")
		}
	})
	t.Run("a refused torrent is 404, is not asked for again at once and is not marked gone", func(t *testing.T) {
		h := newHarness(t, false)
		h.fetch.resp = tracker.Response{Status: 403, Class: tracker.ClassRefused}
		for range 2 {
			if rec := h.get(dl(2)); rec.Code != 404 {
				t.Fatalf("%d, want 404", rec.Code)
			}
		}
		if n := h.fetch.callCount(); n != 1 {
			t.Fatalf("%d fetches, want 1", n)
		}
		if hit, err := h.st.Get(context.Background(), 2); err != nil || hit.Release.GoneAt != nil {
			t.Fatalf("gone_at %v %v", hit.Release.GoneAt, err)
		}
		h.fetch.resp = tracker.Response{Status: 200, Class: tracker.ClassOK, Body: valid}
		if rec := h.get(dl(1)); rec.Code != 200 {
			t.Fatalf("another release: %d, want 200", rec.Code)
		}
	})
	t.Run("a site 404 marks the release gone and returns 404", func(t *testing.T) {
		h := newHarness(t, false)
		h.fetch.resp = tracker.Response{Status: 404, Class: tracker.ClassGone}
		if rec := h.get(dl(2)); rec.Code != 404 {
			t.Fatalf("%d", rec.Code)
		}
		hit, err := h.st.Get(context.Background(), 2)
		if err != nil || hit.Release.GoneAt == nil {
			t.Fatalf("gone_at %v %v", hit.Release.GoneAt, err)
		}
		if n := len(results(t, h.get(api("t=search"))).Channel.Items); n != 4 {
			t.Fatalf("gone release still served: %d items", n)
		}
		if rec := h.get(dl(2)); rec.Code != 404 || h.fetch.callCount() != 1 {
			t.Fatalf("second grab: %d, %d fetches", rec.Code, h.fetch.callCount())
		}
	})
	for _, c := range []struct {
		name  string
		resp  tracker.Response
		err   error
		code  int
		retry string
	}{
		{"gate blocked: 429 with the full remaining block", tracker.Response{}, &tracker.ErrBlocked{Until: now.Add(3 * time.Hour), Reason: "rate limited"}, 429, "10800"},
		{"queue too long: 429 with the expected start", tracker.Response{}, &tracker.ErrWaitTooLong{ExpectedStart: now.Add(95 * time.Second)}, 429, "95"},
		{"queue wait rounds up", tracker.Response{}, &tracker.ErrWaitTooLong{ExpectedStart: now.Add(95*time.Second + time.Millisecond)}, 429, "96"},
		{"auth failed: 503", tracker.Response{}, &tracker.ErrAuthFailed{}, 503, ""},
		{"auth failed class: 503", tracker.Response{Class: tracker.ClassAuthFailed}, nil, 503, ""},
		{"transient: 502", tracker.Response{Class: tracker.ClassTransient}, nil, 502, ""},
		{"transport error: 502", tracker.Response{}, fmt.Errorf("connection reset"), 502, ""},
		{"rate limited with gate deadline: 429", tracker.Response{Class: tracker.ClassRateLimited, BlockedUntil: now.Add(2 * time.Minute)}, nil, 429, "120"},
		{"challenge without a header: 429", tracker.Response{Class: tracker.ClassChallenge}, nil, 429, "1800"},
		{"not a torrent: 429 as a block page", tracker.Response{Status: 200, Class: tracker.ClassOK, Body: []byte("<html>")}, nil, 429, "1800"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, false)
			h.fetch.resp, h.fetch.err = c.resp, c.err
			rec := h.get(dl(2))
			if rec.Code != c.code || rec.Header().Get("Retry-After") != c.retry {
				t.Fatalf("%d Retry-After %q, want %d %q", rec.Code, rec.Header().Get("Retry-After"), c.code, c.retry)
			}
			if rec := h.get(dl(2)); rec.Code != c.code {
				t.Fatalf("failures must not be cached: %d", rec.Code)
			}
			hit, _ := h.st.Get(context.Background(), 2)
			if hit.Release.GoneAt != nil || hit.Release.Infohash != nil {
				t.Fatalf("release changed on failure: %+v", hit.Release)
			}
		})
	}
	t.Run("concurrent requests for one torrent make one site request", func(t *testing.T) {
		h := newHarness(t, false)
		h.fetch.block, h.fetch.started = make(chan struct{}), make(chan struct{})
		var wg sync.WaitGroup
		codes := make([]int, 5)
		for i := range codes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = h.get(dl(2)).Code
			}()
			if i == 0 {
				<-h.fetch.started
			}
		}
		time.Sleep(100 * time.Millisecond)
		close(h.fetch.block)
		wg.Wait()
		for _, c := range codes {
			if c != 200 {
				t.Fatalf("codes %v", codes)
			}
		}
		if n := h.fetch.callCount(); n != 1 {
			t.Fatalf("%d site fetches", n)
		}
	})
	t.Run("a fetch that started completes after its client gave up", func(t *testing.T) {
		h := newHarness(t, false)
		h.fetch.block, h.fetch.started, h.fetch.done = make(chan struct{}), make(chan struct{}), make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			req := httptest.NewRequest(http.MethodGet, dl(2), nil).WithContext(ctx)
			h.h.ServeHTTP(httptest.NewRecorder(), req)
		}()
		<-h.fetch.started
		cancel()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("handler did not return when its client went away")
		}
		close(h.fetch.block)
		<-h.fetch.done
		h.fetch.mu.Lock()
		ctxErr := h.fetch.ctxErr
		h.fetch.mu.Unlock()
		if ctxErr != nil {
			t.Fatalf("fetch context was cancelled with the client: %v", ctxErr)
		}
		// The retry is answered from the cache, and the infohash was recorded.
		deadline := time.Now().Add(5 * time.Second)
		for {
			if rec := h.get(dl(2)); rec.Code == 200 && h.fetch.callCount() == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("retry was not served from the cache (%d fetches)", h.fetch.callCount())
			}
			time.Sleep(10 * time.Millisecond)
		}
		hit, _ := h.st.Get(context.Background(), 2)
		if hit.Release.Infohash == nil {
			t.Fatal("infohash not recorded")
		}
	})
}

func TestHealth(t *testing.T) {
	h := newHarness(t, false)
	if err := h.st.SaveFeedState(context.Background(), store.FeedState{Feed: "latest", LastSuccessAt: now.Add(-72 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	rec := h.get("/health")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	var rep struct {
		Store     string             `json:"store"`
		Feeds     map[string]float64 `json:"feeds"`
		Gate      map[string]any     `json:"gate"`
		Catalogue any                `json:"catalogue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Store != "ok" || rep.Feeds["latest"] != 72*3600 || rep.Catalogue != "off" || rep.Gate["auth_failed"] != false {
		t.Fatalf("%s", rec.Body)
	}
	if _, ok := rep.Gate["blocked_until"]; !ok {
		t.Fatalf("gate lacks blocked_until: %s", rec.Body)
	}
	if rec := h.get("/health?apikey=wrong"); rec.Code != 200 {
		t.Fatalf("health needs no key: %d", rec.Code)
	}
	_ = h.st.Close()
	rec = h.get("/health")
	if rec.Code != 503 {
		t.Fatalf("closed store: %d %s", rec.Code, rec.Body)
	}
	var down struct {
		Store string `json:"store"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &down); err != nil || down.Store == "ok" || down.Store == "" {
		t.Fatalf("%v %s", err, rec.Body)
	}
}

// testTypes is the site-type map a deployment would put in site.types.
var testTypes = map[string]int{
	"SD": search.CatSD, "SD Pack": search.CatSD,
	"HD720p": search.CatHD, "HD720p Pack": search.CatHD, "HD1080p": search.CatHD, "HD1080p Pack": search.CatHD,
	"HD2160p": search.CatUHD, "HD2160p Pack": search.CatUHD,
}

func TestQAtTheLimitIsServed(t *testing.T) {
	h := newHarness(t, false)
	rec := h.get(api("t=search&q=" + strings.Repeat("a", 512)))
	var e errDoc
	if rec.Code != 200 || xml.Unmarshal(rec.Body.Bytes(), &e) == nil && e.Code != 0 {
		t.Fatalf("status %d, error %+v", rec.Code, e)
	}
}

func TestFeedUpsertClearsGoneAtInSearchAndDownload(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, false)
	dl2 := "/download/2?apikey=" + apiKey

	before, err := h.st.Get(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}

	h.fetch.resp = tracker.Response{Status: 404, Class: tracker.ClassGone}
	if rec := h.get(dl2); rec.Code != 404 {
		t.Fatalf("first download: %d, want 404", rec.Code)
	}
	if len(results(t, h.get(api("t=search&q=beta"))).Channel.Items) != 0 {
		t.Fatal("gone release still returned in search")
	}
	if rec := h.get(dl2); rec.Code != 404 || h.fetch.callCount() != 1 {
		t.Fatalf("gone download: code=%d fetches=%d, want 404 and 1", rec.Code, h.fetch.callCount())
	}

	reseen := before.Release
	reseen.LastSeenAt = now
	st, err := h.st.UpsertFeedItems(ctx, []model.Release{reseen}, func(model.Release) model.Keys { return before.Keys })
	if err != nil || st.Seen != 1 {
		t.Fatalf("upsert feed: %+v %v", st, err)
	}

	if items := results(t, h.get(api("t=search&q=beta"))).Channel.Items; len(items) == 0 {
		t.Fatal("reappeared release missing from search")
	}
	h.fetch.resp = tracker.Response{Status: 200, Class: tracker.ClassOK, Body: valid}
	rec := h.get(dl2)
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), valid) {
		t.Fatalf("download after reappearance: %d %q, want 200", rec.Code, rec.Body)
	}
	if h.fetch.callCount() != 2 {
		t.Fatalf("fetches=%d, want 2", h.fetch.callCount())
	}
}

type errSearcher struct{ err error }

func (e errSearcher) Do(context.Context, search.Params) (search.Result, error) {
	return search.Result{}, e.err
}

func (errSearcher) CategoryOf(string) (int, bool) { return 0, false }

func TestSearchErrorLogsCanonicalFunction(t *testing.T) {
	var buf bytes.Buffer
	srv := torznab.New(torznab.Config{
		APIKey: apiKey,
		Logger: slog.New(slog.NewTextHandler(&buf, nil)),
	}, torznab.Deps{
		Search: errSearcher{err: errors.New("boom")},
	})
	h := srv.Handler()
	for _, fn := range []string{"search", "tvsearch"} {
		buf.Reset()
		req := httptest.NewRequest("GET", "/api?apikey="+apiKey+"&t="+fn, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s: status %d, want 500", fn, rec.Code)
		}
		if !strings.Contains(buf.String(), "t="+fn) {
			t.Fatalf("%s: log %q missing canonical t=%s", fn, buf.String(), fn)
		}
	}
}

func TestInternalTagAttribute(t *testing.T) {
	yes, no := true, false
	marked := newHarness(t, false,
		searchtest.Spec{ID: 1, Name: "internal show", Type: "HD1080p", Season: I(1), Ep: I(1), Forms: std, Imported: true, Internal: &yes},
		searchtest.Spec{ID: 2, Name: "regular show", Type: "HD1080p", Season: I(1), Ep: I(2), Forms: std, Imported: true, Internal: &no},
		searchtest.Spec{ID: 3, Name: "plain show", Type: "HD1080p", Season: I(1), Ep: I(3), Forms: std},
	)
	baseline := newHarness(t, false,
		searchtest.Spec{ID: 2, Name: "regular show", Type: "HD1080p", Season: I(1), Ep: I(2), Forms: std, Imported: true},
		searchtest.Spec{ID: 3, Name: "plain show", Type: "HD1080p", Season: I(1), Ep: I(3), Forms: std},
	)

	for _, q := range []string{"t=search", "t=tvsearch&q=internal+show"} {
		r := results(t, marked.get(api(q)))
		by := map[string]item{}
		for _, it := range r.Channel.Items {
			by[it.GUID] = it
		}
		if got := by["rss2torznab-1"].attrs("tag"); !slices.Equal(got, []string{"internal"}) {
			t.Errorf("%s: marked item tag attrs = %v, want [internal]", q, got)
		}
	}

	// Unmarked (false or nil) releases produce output identical to before.
	for _, q := range []string{"t=search&q=regular+show", "t=search&q=plain+show"} {
		gotRec := marked.get(api(q))
		wantRec := baseline.get(api(q))
		if gotRec.Body.String() != wantRec.Body.String() {
			t.Errorf("%s: unmarked XML changed:\ngot:\n%s\nwant:\n%s", q, gotRec.Body.String(), wantRec.Body.String())
		}
	}
}
