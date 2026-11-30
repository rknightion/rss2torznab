package torznab_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/qbit"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
	"github.com/rknightion/rss2torznab/internal/torznab"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

type fakeRenamer struct {
	mu   sync.Mutex
	jobs []qbit.Job
}

func (f *fakeRenamer) Watch(j qbit.Job) { f.mu.Lock(); defer f.mu.Unlock(); f.jobs = append(f.jobs, j) }

func renameServer(t *testing.T) (*torznab.Server, *harness, *fakeRenamer) {
	t.Helper()
	st := searchtest.Open(t)
	searchtest.Seed(t, st, defaultSpecs()...)
	ft := &fakeFetch{resp: tracker.Response{Status: 200, Class: tracker.ClassOK, Body: valid}}
	rn := &fakeRenamer{}
	srv := torznab.New(torznab.Config{APIKey: apiKey, PublicURL: "http://rss2torznab:8080", Now: func() time.Time { return now }}, torznab.Deps{
		Search:   search.New(st, searchtest.Fold, searchtest.Renderer{}, nil, search.Options{TypeCategories: testTypes}),
		Releases: st, Fetch: ft, Source: fakeSource{}, Renamer: rn,
	})
	return srv, &harness{st: st, fetch: ft, h: srv.Handler()}, rn
}

func TestDownloadURLCarriesTheServedTitle(t *testing.T) {
	_, h, rn := renameServer(t)
	var doc rss
	decode(t, h.get(api("t=tvsearch")).Body.Bytes(), &doc)
	items := doc.Channel.Items
	if len(items) == 0 {
		t.Fatal("no items")
	}
	named := 0
	for _, it := range items {
		u, err := url.Parse(it.Enclosure.URL)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		switch name := q.Get("name"); {
		case q.Get("form") == "oneoff" && name != "":
			t.Errorf("one-off carries a name: %s", name)
		case name != "":
			named++
			if name != it.Title {
				t.Errorf("name %q, title %q", name, it.Title)
			}
		}
	}
	if named == 0 {
		t.Fatal("no download URL carries a name")
	}
	if len(rn.jobs) != 0 {
		t.Fatal("a search started a rename")
	}
}

func TestDownloadStartsARename(t *testing.T) {
	srv, h, rn := renameServer(t)
	dl := func(q string) string { return "/download/2?apikey=" + apiKey + q }
	const good = "&form=umbrella&name=Show.S2026E01-GRP"
	for range 2 { // from the site, then from the cache
		if rec := h.get(dl(good)); rec.Code != 200 {
			t.Fatal(rec.Code)
		}
	}
	if rec := h.get(dl("&form=pack&name=Show.S01-GRP")); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	want := []qbit.Job{
		{ReleaseID: 2, Infohash: hash40, Title: "Show.S2026E01-GRP", Files: true},
		{ReleaseID: 2, Infohash: hash40, Title: "Show.S2026E01-GRP", Files: true},
		{ReleaseID: 2, Infohash: hash40, Title: "Show.S01-GRP"},
	}
	if len(rn.jobs) != len(want) {
		t.Fatalf("jobs %+v", rn.jobs)
	}
	for i := range want {
		if rn.jobs[i] != want[i] {
			t.Errorf("job %d: %+v, want %+v", i, rn.jobs[i], want[i])
		}
	}
	rn.jobs = nil
	for _, q := range []string{"&form=umbrella", "&form=oneoff&name=A.2020", "&name=A", "&form=umbrella&name=..%2Fx", "&form=umbrella&name=a%2Fb", "&form=umbrella&name=a%20b"} {
		if rec := h.get(dl(q)); rec.Code != 200 {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
	// The web interface's downloads are not Sonarr's grabs.
	for _, j := range rn.jobs {
		if j != (qbit.Job{ReleaseID: 2, Infohash: hash40}) {
			t.Errorf("job renames without a usable title: %+v", j)
		}
	}
	rn.jobs = nil
	rec := httptest.NewRecorder()
	srv.ServeTorrent(rec, httptest.NewRequest(http.MethodGet, "/x?form=umbrella&name=A", nil), 2)
	if rec.Code != 200 {
		t.Error(rec.Code)
	}
	if len(rn.jobs) != 0 {
		t.Errorf("unexpected jobs %+v", rn.jobs)
	}
}
