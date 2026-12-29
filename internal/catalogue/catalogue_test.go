package catalogue

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/store"
	_ "modernc.org/sqlite"
)

const testKey = "PLACEHOLDERKEY"

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/series.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sonarr serves the fixture, or a failure when *mode is set.
func sonarr(t *testing.T, body []byte, mode *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/series" || r.Header.Get("X-Api-Key") != testKey {
			http.Error(w, "unauthorised", http.StatusUnauthorized)
			return
		}
		switch mode.Load() {
		case 1:
			http.Error(w, "boom", http.StatusInternalServerError)
		case 2:
			_, _ = w.Write([]byte("{not json"))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func keysFor(name, country string) model.Keys {
	return model.Keys{NameFold: " " + normalise.Fold(name) + " ", Country: country}
}

func TestMatcher(t *testing.T) {
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	st := openStore(t)
	c := New(st, srv.URL, testKey)
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	m := c.Matcher()
	tests := []struct {
		name    string
		release string
		country string
		want    int64 // 0 means no match
	}{
		{"exact", "Harbour Lights", "", 1001},
		{"exact alternate title", "Quiz Night Live", "", 1002},
		{"year stripped, one series", "Still Water", "", 1003},
		{"alternate title of a year series", "Calm Water", "", 1003},
		{"year form itself", "Still Water 2015", "", 1003},
		{"country tag matches the country title", "Skyline", "AU", 1004},
		{"country tag never matches the year title", "Skyline", "NZ", 0},
		{"no tag takes the year-stripped series", "Skyline", "", 1005},
		{"ambiguous year-stripped form", "Tarn", "", 0},
		{"each year title still matches whole", "Tarn 2020", "", 1007},
		{"leading the and apostrophe", "Cobblers Daughter", "", 1008},
		{"ampersand", "Rock and Roll Hour", "", 1009},
		{"country already in the name", "Reef Patrol AU", "AU", 1010},
		{"country tag only on a plain title", "Harbour Lights", "AU", 0},
		{"unknown", "Nothing Like It", "", 0},
		{"series without a tvdb id is skipped", "No Id Show", "", 0},
		{"empty name", "", "", 0},
	}
	for _, tt := range tests {
		got, ok := m.Match(keysFor(tt.release, tt.country))
		if tt.want == 0 {
			if ok {
				t.Errorf("%s: matched %d, want no match", tt.name, got.TVDBID)
			}
			continue
		}
		if !ok || got.TVDBID != tt.want {
			t.Errorf("%s: got %d, %v; want %d", tt.name, got.TVDBID, ok, tt.want)
		}
	}
	if got, _ := m.Match(keysFor("Skyline", "AU")); got.Title != "Skyline (AU)" {
		t.Errorf("matched series carries the Sonarr title for name echo: %q", got.Title)
	}
}

func TestTitlesForAndSeriesType(t *testing.T) {
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	c := New(openStore(t), srv.URL, testKey)
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	m := c.Matcher()
	titles := m.TitlesFor(1003)
	for _, want := range []string{" still water 2015 ", " calm water "} {
		if !slices.Contains(titles, want) {
			t.Errorf("TitlesFor(1003) = %q, missing %q", titles, want)
		}
	}
	if slices.Contains(titles, " still water ") {
		t.Errorf("TitlesFor(1003) = %q: the year-stripped form is a guess, not a title", titles)
	}
	if got := m.TitlesFor(424242); got != nil {
		t.Errorf("unknown id gives %q", got)
	}
	if got := m.SeriesType(1002); got != "daily" {
		t.Errorf("SeriesType(1002) = %q, want daily", got)
	}
	if got := m.SeriesType(1001); got != "standard" {
		t.Errorf("SeriesType(1001) = %q, want standard", got)
	}
	if got := m.SeriesType(424242); got != "" {
		t.Errorf("SeriesType(unknown) = %q", got)
	}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "rss2torznab.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func seed(t *testing.T, st *store.Store, imported bool, id int64, title string, tvdb *int64) {
	t.Helper()
	prof, err := normalise.ProfileFromConfig(config.Site{ReleaseGroup: "EXAMPLEGRP", CountryTags: []string{"AU"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	r := model.Release{TorrentID: id, RawTitle: title, Type: "HD1080p", SizeBytes: 1 << 30, PublishedAt: now.Add(time.Duration(id) * time.Minute),
		Source: "feed:main", FirstSeenAt: now, LastSeenAt: now, SeenCount: 1, TVDBID: tvdb}
	keys := func(r model.Release) model.Keys { return normalise.Parse(r, prof).Keys() }
	var err2 error
	if imported {
		r.Source = "import"
		r.TVDBSource = model.TVDBSourceImport
		_, err2 = st.UpsertImported(context.Background(), []model.Release{r}, keys)
	} else {
		_, err2 = st.UpsertFeedItems(context.Background(), []model.Release{r}, keys)
	}
	if err2 != nil {
		t.Fatal(err2)
	}
}

func tvdbOf(t *testing.T, st *store.Store, id int64) (int64, string) {
	t.Helper()
	h, err := st.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if h.Release.TVDBID == nil {
		return 0, h.Release.TVDBSource
	}
	return *h.Release.TVDBID, h.Release.TVDBSource
}

func TestRefreshStoresCatalogueAndRecomputesTVDB(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	st := openStore(t)
	seed(t, st, false, 1, "Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]", nil)
	seed(t, st, false, 2, "Still Water S02E01 [1080p mp4]", nil)
	seed(t, st, false, 3, "Skyline S01E01 [1080p mp4] [AU]", nil)
	seed(t, st, false, 4, "Tarn S01E01 [1080p mp4]", nil)
	seed(t, st, false, 5, "Unrelated Show S01E01 [1080p mp4]", nil)
	imp := int64(999)
	seed(t, st, true, 6, "Harbour Lights S12E33 (Nov 28 2026) [1080p mp4 subs]", &imp)

	c := New(st, srv.URL, testKey)
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]int64{1: 1001, 2: 1003, 3: 1004, 4: 0, 5: 0, 6: 999} {
		got, src := tvdbOf(t, st, id)
		if got != want {
			t.Errorf("release %d: tvdb %d, want %d", id, got, want)
		}
		if want != 0 && want != 999 && src != model.TVDBSourceCatalogue {
			t.Errorf("release %d: source %q, want catalogue", id, src)
		}
	}
	if _, src := tvdbOf(t, st, 6); src != model.TVDBSourceImport {
		t.Errorf("imported id lost its source: %q", src)
	}
	series, at, err := st.Catalogue(ctx)
	if err != nil || len(series) != 10 || at.IsZero() {
		t.Fatalf("stored catalogue: %d series, %v, %v", len(series), at, err)
	}
	if c.RefreshedAt().IsZero() {
		t.Error("RefreshedAt not set")
	}

	// A later refresh drops a match the catalogue no longer supports.
	var trimmed = []byte(`[{"id":1,"title":"Harbour Lights","tvdbId":1001,"seriesType":"standard"}]`)
	srv2 := sonarr(t, trimmed, &mode)
	c2 := New(st, srv2.URL, testKey)
	if err := c2.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := tvdbOf(t, st, 2); got != 0 {
		t.Errorf("release 2 kept stale tvdb %d", got)
	}
	if got, _ := tvdbOf(t, st, 1); got != 1001 {
		t.Errorf("release 1 lost its tvdb: %d", got)
	}
}

func TestDailySeriesYearMatchesCatalogue(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	srv := sonarr(t, []byte(`[
		{"id":1,"title":"Cedar Point","tvdbId":1001,"seriesType":"daily"},
		{"id":2,"title":"Cedar Point (2024)","tvdbId":1002,"seriesType":"daily"}
	]`), &mode)
	st := openStore(t)
	seed(t, st, false, 1, "Cedar Point (2024) - Special Guest (29 Nov 2026) [1080p]", nil)
	if err := New(st, srv.URL, testKey).Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := tvdbOf(t, st, 1); got != 1002 {
		t.Errorf("daily release matched TVDB id %d, want 1002", got)
	}
	hits, err := st.Search(ctx, store.SearchQuery{
		Tokens: []string{"special", "guest"}, IncludeEpisodeTitle: true,
		AirDate: &model.Date{Year: 2026, Month: 11, Day: 29},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Release.TorrentID != 1 {
		t.Errorf("subtitle search matched %d releases, want the daily release", len(hits))
	}

	seed(t, st, false, 2, "Cedar Point (2024) [720p] - Guest Panel (30 Nov 2026)", nil)
	hits, err = st.Search(ctx, store.SearchQuery{
		Tokens: []string{"guest", "panel"}, IncludeEpisodeTitle: true,
		AirDate: &model.Date{Year: 2026, Month: 11, Day: 30},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Release.TorrentID != 2 {
		t.Errorf("subtitle search after a tag matched %d releases, want the daily release", len(hits))
	}
}

func TestRefreshRequiresFinalSonarrURL(t *testing.T) {
	var received atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Store(true)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != testKey {
			t.Error("expected the key at the configured server")
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()

	err := New(openStore(t), srv.URL, testKey).Refresh(context.Background())
	if received.Load() {
		t.Error("expected requests only at the configured server")
	}
	if err == nil || !strings.Contains(err.Error(), "configure the final URL") {
		t.Fatalf("expected final URL guidance, got %v", err)
	}
}

func TestFailedRefreshKeepsOldCatalogue(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	st := openStore(t)
	seed(t, st, false, 1, "Harbour Lights S12E34 [1080p mp4]", nil)
	c := New(st, srv.URL, testKey)
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	before := c.RefreshedAt()

	for _, m := range []int32{1, 2} {
		mode.Store(m)
		if err := c.Refresh(ctx); err == nil {
			t.Fatalf("mode %d: refresh succeeded", m)
		}
		if _, ok := c.Matcher().Match(keysFor("Harbour Lights", "")); !ok {
			t.Errorf("mode %d: matcher lost the old catalogue", m)
		}
		series, _, err := st.Catalogue(ctx)
		if err != nil || len(series) != 10 {
			t.Errorf("mode %d: stored catalogue is %d series, %v", m, len(series), err)
		}
		if got, _ := tvdbOf(t, st, 1); got != 1001 {
			t.Errorf("mode %d: tvdb id changed to %d", m, got)
		}
		if !c.RefreshedAt().Equal(before) {
			t.Errorf("mode %d: RefreshedAt moved", m)
		}
	}

	// A wrong key is a failure too, and the error never carries the key.
	bad := New(st, srv.URL, "WRONGKEY")
	mode.Store(0)
	err := bad.Refresh(ctx)
	if err == nil {
		t.Fatal("wrong key accepted")
	}
	if msg := err.Error(); len(msg) == 0 || strings.Contains(msg, "WRONGKEY") {
		t.Errorf("error %q", msg)
	}
}

func TestRefreshFailingAfterCatalogueWriteChangesNothing(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	path := filepath.Join(t.TempDir(), "rss2torznab.db")
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	seed(t, st, false, 1, "Harbour Lights S12E34 [1080p mp4]", nil)
	c := New(st, srv.URL, testKey)
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	before := c.RefreshedAt()

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(ctx, `CREATE TRIGGER fail_tvdb BEFORE UPDATE OF tvdb_id ON releases BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	// Change tvdbId so the diff-only refresh (#122) executes an UPDATE on releases and hits fail_tvdb.
	trimmed := []byte(`[{"id":1,"title":"Harbour Lights","tvdbId":2001,"seriesType":"standard"}]`)
	c2 := New(st, sonarr(t, trimmed, &mode).URL, testKey)
	if err := c2.Refresh(ctx); err == nil {
		t.Fatal("refresh succeeded")
	}
	if series, _, err := st.Catalogue(ctx); err != nil || len(series) != 10 {
		t.Errorf("stored catalogue is %d series, %v", len(series), err)
	}
	if got, _ := tvdbOf(t, st, 1); got != 1001 {
		t.Errorf("tvdb id changed to %d", got)
	}
	if _, ok := c2.Matcher().Match(keysFor("Harbour Lights", "")); ok {
		t.Error("matcher swapped despite failure")
	}
	if !c.RefreshedAt().Equal(before) || !c2.RefreshedAt().IsZero() {
		t.Error("RefreshedAt moved")
	}
}

func TestRefreshKeepsReleaseStoredDuringRefresh(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	st := openStore(t)
	seed(t, st, false, 1, "Harbour Lights S12E34 [1080p mp4]", nil)

	c := New(st, srv.URL, testKey)
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	// Simulate the poller storing a release with its catalogue TVDB id (and an imported
	// release) between the refresh read and the write transaction on base.
	baseTime := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	injected := false
	c.now = func() time.Time {
		n := calls.Add(1)
		if n == 2 && !injected {
			injected = true
			prof, err := normalise.ProfileFromConfig(config.Site{ReleaseGroup: "EXAMPLEGRP", CountryTags: []string{"AU"}})
			if err != nil {
				t.Fatal(err)
			}
			keys := func(r model.Release) model.Keys { return normalise.Parse(r, prof).Keys() }
			r := model.Release{
				TorrentID:   2,
				RawTitle:    "Harbour Lights S12E35 [1080p mp4]",
				Type:        "HD1080p",
				SizeBytes:   1 << 30,
				PublishedAt: baseTime,
				Source:      "feed:main",
				FirstSeenAt: baseTime,
				LastSeenAt:  baseTime,
				SeenCount:   1,
			}
			c.Matcher().Annotate(&r, keys(r))
			if r.TVDBID == nil || *r.TVDBID != 1001 || r.TVDBSource != model.TVDBSourceCatalogue {
				t.Fatalf("annotated release = %v, %q; want 1001, catalogue", r.TVDBID, r.TVDBSource)
			}
			if _, err := st.UpsertFeedItems(ctx, []model.Release{r}, keys); err != nil {
				t.Fatal(err)
			}
			imp := int64(888)
			seed(t, st, true, 3, "Unrelated Show S01E01 [1080p mp4]", &imp)
		}
		return baseTime.Add(time.Duration(n) * time.Second)
	}

	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !injected {
		t.Fatal("hook did not run during refresh")
	}
	if got, src := tvdbOf(t, st, 2); got != 1001 || src != model.TVDBSourceCatalogue {
		t.Errorf("release 2 stored during refresh: tvdb=%d source=%q, want 1001 %q", got, src, model.TVDBSourceCatalogue)
	}
	if got, src := tvdbOf(t, st, 3); got != 888 || src != model.TVDBSourceImport {
		t.Errorf("imported release 3 stored during refresh: tvdb=%d source=%q, want 888 %q", got, src, model.TVDBSourceImport)
	}
}

func TestRefreshDiffOnlyUpdates(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	path := filepath.Join(t.TempDir(), "rss2torznab.db")
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	seed(t, st, false, 1, "Harbour Lights S12E34 [1080p mp4]", nil)  // unchanged (1001 -> 1001)
	seed(t, st, false, 2, "Still Water S02E01 [1080p mp4]", nil)     // removed (1003 -> 0)
	seed(t, st, false, 3, "Quiz Night Live S01E01 [1080p mp4]", nil) // changed (1002 -> 2002)
	seed(t, st, false, 4, "Reef Patrol S01E01 [1080p mp4] [AU]", nil)
	seed(t, st, false, 5, "Unrelated Show S01E01 [1080p mp4]", nil)
	imp := int64(999)
	seed(t, st, true, 6, "Harbour Lights S12E33 [1080p mp4]", &imp)

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(ctx, `
		CREATE TABLE release_updates (n INTEGER NOT NULL);
		INSERT INTO release_updates VALUES (0);
		CREATE TRIGGER count_release_updates AFTER UPDATE ON releases BEGIN
			UPDATE release_updates SET n = n + 1;
		END;
	`); err != nil {
		t.Fatal(err)
	}
	updates := func() int {
		var n int
		if err := raw.QueryRowContext(ctx, `SELECT n FROM release_updates`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	resetUpdates := func() {
		if _, err := raw.ExecContext(ctx, `UPDATE release_updates SET n = 0`); err != nil {
			t.Fatal(err)
		}
	}

	firstSeries := []byte(`[
		{"id":1,"title":"Harbour Lights","tvdbId":1001,"seriesType":"standard"},
		{"id":2,"title":"Quiz Night Live","tvdbId":1002,"seriesType":"daily"},
		{"id":3,"title":"Still Water (2015)","tvdbId":1003,"seriesType":"standard"}
	]`)
	c := New(st, sonarr(t, firstSeries, &mode).URL, testKey)
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := updates(); got != 3 {
		t.Fatalf("initial refresh updated %d rows, want 3", got)
	}

	// An unchanged refresh updates zero releases rows.
	resetUpdates()
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := updates(); got != 0 {
		t.Fatalf("unchanged refresh updated %d rows, want 0", got)
	}

	// Next refresh keeps Harbour Lights (1001), drops Still Water (1003), changes Quiz Night Live (1002->2002),
	// and adds Reef Patrol (1010); Unrelated Show and imported release 6 are untouched.
	resetUpdates()
	secondSeries := []byte(`[
		{"id":1,"title":"Harbour Lights","tvdbId":1001,"seriesType":"standard"},
		{"id":2,"title":"Quiz Night Live","tvdbId":2002,"seriesType":"daily"},
		{"id":4,"title":"Reef Patrol AU","tvdbId":1010,"seriesType":"standard"}
	]`)
	c2 := New(st, sonarr(t, secondSeries, &mode).URL, testKey)
	if err := c2.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := updates(); got != 3 {
		t.Fatalf("diff refresh updated %d rows, want 3", got)
	}
	want := map[int64]struct {
		id  int64
		src string
	}{
		1: {1001, model.TVDBSourceCatalogue},
		2: {0, ""},
		3: {2002, model.TVDBSourceCatalogue},
		4: {1010, model.TVDBSourceCatalogue},
		5: {0, ""},
		6: {999, model.TVDBSourceImport},
	}
	for id, w := range want {
		gotID, gotSrc := tvdbOf(t, st, id)
		if gotID != w.id || gotSrc != w.src {
			t.Errorf("release %d: got (%d, %q), want (%d, %q)", id, gotID, gotSrc, w.id, w.src)
		}
	}
}

func TestLoadRestoresStoredCatalogue(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	st := openStore(t)
	if err := New(st, srv.URL, testKey).Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	c := New(st, srv.URL, testKey)
	if _, ok := c.Matcher().Match(keysFor("Harbour Lights", "")); ok {
		t.Fatal("a new Catalogue matches before Load")
	}
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if got, ok := c.Matcher().Match(keysFor("Harbour Lights", "")); !ok || got.TVDBID != 1001 {
		t.Errorf("after Load: %d, %v", got.TVDBID, ok)
	}
	if c.RefreshedAt().IsZero() {
		t.Error("Load did not restore RefreshedAt")
	}
}

func TestAnnotate(t *testing.T) {
	m := NewMatcher([]store.Series{{TVDBID: 1001, Title: "Harbour Lights", SeriesType: "standard", TitlesFold: []string{" harbour lights "}}})
	k := keysFor("Harbour Lights", "")

	var fresh model.Release
	m.Annotate(&fresh, k)
	if fresh.TVDBID == nil || *fresh.TVDBID != 1001 || fresh.TVDBSource != model.TVDBSourceCatalogue {
		t.Errorf("fresh release: %v %q", fresh.TVDBID, fresh.TVDBSource)
	}
	imp := int64(999)
	kept := model.Release{TVDBID: &imp, TVDBSource: model.TVDBSourceImport}
	m.Annotate(&kept, k)
	if *kept.TVDBID != 999 || kept.TVDBSource != model.TVDBSourceImport {
		t.Errorf("imported id replaced: %d %q", *kept.TVDBID, kept.TVDBSource)
	}
	var nilM *Matcher
	var none model.Release
	nilM.Annotate(&none, k)
	if none.TVDBID != nil {
		t.Error("nil matcher set an id")
	}
}

func TestFailedRefreshRecordsFailedAtAndSuccessClearsIt(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	srv := sonarr(t, fixture(t), &mode)
	st := openStore(t)

	var nilCat *Catalogue
	if !nilCat.FailedAt().IsZero() {
		t.Fatal("nil catalogue reported FailedAt")
	}

	c := New(st, srv.URL, testKey)
	t0 := time.Date(2026, 11, 30, 10, 15, 0, 0, time.UTC)
	now := t0
	c.now = func() time.Time { return now }

	if !c.FailedAt().IsZero() {
		t.Fatalf("initial FailedAt = %v, want zero", c.FailedAt())
	}

	// Cancelled context must not record a failure.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	_ = c.Refresh(cctx)
	if !c.FailedAt().IsZero() {
		t.Fatalf("cancelled refresh set FailedAt = %v", c.FailedAt())
	}

	// Failed refresh with empty catalogue sets FailedAt.
	mode.Store(1)
	if err := c.Refresh(ctx); err == nil {
		t.Fatal("expected refresh failure")
	}
	if !c.FailedAt().Equal(t0) {
		t.Fatalf("FailedAt = %v, want %v", c.FailedAt(), t0)
	}
	if !c.RefreshedAt().IsZero() {
		t.Fatalf("RefreshedAt = %v, want zero", c.RefreshedAt())
	}

	// Next successful refresh clears FailedAt and sets RefreshedAt.
	now = t0.Add(time.Minute)
	mode.Store(0)
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !c.FailedAt().IsZero() {
		t.Fatalf("FailedAt after success = %v, want zero", c.FailedAt())
	}
	if !c.RefreshedAt().Equal(now) {
		t.Fatalf("RefreshedAt = %v, want %v", c.RefreshedAt(), now)
	}

	// Later failure records new FailedAt while keeping last good RefreshedAt and Matcher.
	goodAt := c.RefreshedAt()
	now = t0.Add(2 * time.Minute)
	mode.Store(2)
	if err := c.Refresh(ctx); err == nil {
		t.Fatal("expected refresh failure on bad json")
	}
	if !c.FailedAt().Equal(now) {
		t.Fatalf("FailedAt = %v, want %v", c.FailedAt(), now)
	}
	if !c.RefreshedAt().Equal(goodAt) {
		t.Fatalf("RefreshedAt moved to %v, want %v", c.RefreshedAt(), goodAt)
	}
	if _, ok := c.Matcher().Match(keysFor("Harbour Lights", "")); !ok {
		t.Fatal("matcher lost stored catalogue after failed refresh")
	}
}

func TestRefreshTMDBMatchingAndPrecedence(t *testing.T) {
	ctx := context.Background()
	var mode atomic.Int32
	seriesJSON := []byte(`[
		{"id":1,"title":"Harbour Lights","tvdbId":1001,"tmdbId":0,"seriesType":"standard"},
		{"id":2,"title":"Still Water","tvdbId":1003,"tmdbId":555,"seriesType":"standard"},
		{"id":3,"title":"Twin Show One","tvdbId":1006,"tmdbId":777,"seriesType":"standard"},
		{"id":4,"title":"Twin Show Two","tvdbId":1007,"tmdbId":777,"seriesType":"standard"}
	]`)
	srv := sonarr(t, seriesJSON, &mode)
	st := openStore(t)

	prof, err := normalise.ProfileFromConfig(config.Site{ReleaseGroup: "EXAMPLEGRP"})
	if err != nil {
		t.Fatal(err)
	}
	keys := func(r model.Release) model.Keys { return normalise.Parse(r, prof).Keys() }
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	seedTMDB := func(id int64, title string, tvdb, tmdb *int64) {
		r := model.Release{
			TorrentID: id, RawTitle: title, Type: "HD1080p", SizeBytes: 1 << 30,
			PublishedAt: now.Add(time.Duration(id) * time.Minute),
			Source:      "import", FirstSeenAt: now, LastSeenAt: now, SeenCount: 1,
			TVDBID: tvdb, TMDBID: tmdb,
		}
		if tvdb != nil {
			r.TVDBSource = model.TVDBSourceImport
		}
		if _, err := st.UpsertImported(ctx, []model.Release{r}, keys); err != nil {
			t.Fatal(err)
		}
	}

	i64 := func(v int64) *int64 { return &v }
	// 1: TMDB 555 maps to 1003 even with no name match.
	seedTMDB(1, "Completely Unrelated S01E01 [1080p]", nil, i64(555))
	// 2: TMDB 555 beats name match ("Harbour Lights" -> 1001).
	seedTMDB(2, "Harbour Lights S01E01 [1080p]", nil, i64(555))
	// 3: Import TVDB 999 beats TMDB 555 and name match.
	seedTMDB(3, "Harbour Lights S01E02 [1080p]", i64(999), i64(555))
	// 4: Unmapped TMDB 888 falls back to name match ("Harbour Lights" -> 1001).
	seedTMDB(4, "Harbour Lights S01E03 [1080p]", nil, i64(888))
	// 5: Ambiguous TMDB 777 falls back to name match ("Harbour Lights" -> 1001).
	seedTMDB(5, "Harbour Lights S01E04 [1080p]", nil, i64(777))
	// 6: Ambiguous TMDB 777 with no name match stays unmatched.
	seedTMDB(6, "No Match Here S01E01 [1080p]", nil, i64(777))
	// 7: Nil TMDB (e.g. movie or no kind) with no name match stays unmatched.
	seedTMDB(7, "Random Film (2024)", nil, nil)

	c := New(st, srv.URL, testKey)
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64]struct {
		tvdb int64
		src  string
	}{
		1: {1003, model.TVDBSourceCatalogue},
		2: {1003, model.TVDBSourceCatalogue},
		3: {999, model.TVDBSourceImport},
		4: {1001, model.TVDBSourceCatalogue},
		5: {1001, model.TVDBSourceCatalogue},
		6: {0, ""},
		7: {0, ""},
	} {
		got, src := tvdbOf(t, st, id)
		if got != want.tvdb || src != want.src {
			t.Errorf("release %d: got (%d, %q), want (%d, %q)", id, got, src, want.tvdb, want.src)
		}
	}

	// Reloading from store preserves TMDB matching on Matcher.
	c2 := New(st, srv.URL, testKey)
	if err := c2.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if se, ok := c2.Matcher().MatchTMDB(555); !ok || se.TVDBID != 1003 {
		t.Errorf("after Load MatchTMDB(555) = (%+v, %v), want 1003", se, ok)
	}
	if _, ok := c2.Matcher().MatchTMDB(777); ok {
		t.Error("after Load MatchTMDB(777) matched despite ambiguity")
	}

	// SeriesFor checks TVDB id (without falling back when unknown), then TMDB id, then name.
	m := c2.Matcher()
	kHarbour := keysFor("Harbour Lights", "")
	if se, ok := m.SeriesFor(model.Release{TVDBID: i64(1003), TMDBID: i64(555)}, kHarbour); !ok || se.TVDBID != 1003 {
		t.Errorf("SeriesFor known TVDB = (%+v, %v), want 1003", se, ok)
	}
	if se, ok := m.SeriesFor(model.Release{TVDBID: i64(9999), TMDBID: i64(555)}, kHarbour); ok {
		t.Errorf("SeriesFor unknown TVDB = %+v, want no match (must not fall back)", se)
	}
	if se, ok := m.SeriesFor(model.Release{TMDBID: i64(555)}, kHarbour); !ok || se.TVDBID != 1003 {
		t.Errorf("SeriesFor TMDB = (%+v, %v), want 1003", se, ok)
	}
	if se, ok := m.SeriesFor(model.Release{TMDBID: i64(777)}, kHarbour); !ok || se.TVDBID != 1001 {
		t.Errorf("SeriesFor ambiguous TMDB fallback = (%+v, %v), want 1001", se, ok)
	}
}

func TestExplicitYearlessAlternateTitle(t *testing.T) {
	ctx := context.Background()

	t.Run("explicit yearless alternate stays in TitlesFor, beats guess, and survives reload", func(t *testing.T) {
		var mode atomic.Int32
		seriesJSON := []byte(`[
			{"id":1,"title":"Still Water (2015)","tvdbId":2001,"seriesType":"standard","alternateTitles":[{"title":"Still Water"}]},
			{"id":2,"title":"Still Water (2020)","tvdbId":2002,"seriesType":"standard","alternateTitles":[]},
			{"id":3,"title":"Harbour Lights (2018)","tvdbId":2003,"seriesType":"standard","alternateTitles":[{"title":"Harbour Lights (2018)"}]}
		]`)
		srv := sonarr(t, seriesJSON, &mode)
		st := openStore(t)

		c := New(st, srv.URL, testKey)
		if err := c.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		c2 := New(st, srv.URL, testKey)
		if err := c2.Load(ctx); err != nil {
			t.Fatal(err)
		}

		for name, m := range map[string]*Matcher{"refresh": c.Matcher(), "reload": c2.Matcher()} {
			titles2001 := m.TitlesFor(2001)
			for _, want := range []string{" still water 2015 ", " still water "} {
				if !slices.Contains(titles2001, want) {
					t.Errorf("%s: TitlesFor(2001) = %q, missing %q", name, titles2001, want)
				}
			}
			if got := m.TitlesFor(2002); slices.Contains(got, " still water ") {
				t.Errorf("%s: TitlesFor(2002) = %q, year-stripped guess leaked into TitlesFor", name, got)
			}
			if got := m.TitlesFor(2003); slices.Contains(got, " harbour lights ") {
				t.Errorf("%s: TitlesFor(2003) = %q, year-stripped guess from alternate leaked into TitlesFor", name, got)
			}
			if se, ok := m.Match(keysFor("Still Water", "")); !ok || se.TVDBID != 2001 {
				t.Errorf("%s: Match(Still Water) = (%d, %v), want 2001", name, se.TVDBID, ok)
			}
			if se, ok := m.Match(keysFor("Still Water 2020", "")); !ok || se.TVDBID != 2002 {
				t.Errorf("%s: Match(Still Water 2020) = (%d, %v), want 2002", name, se.TVDBID, ok)
			}
		}
	})

	t.Run("competing main title beats explicit alternate title", func(t *testing.T) {
		var mode atomic.Int32
		seriesJSON := []byte(`[
			{"id":1,"title":"Echo Ridge","tvdbId":2010,"seriesType":"standard","alternateTitles":[]},
			{"id":2,"title":"Echo Ridge (2010)","tvdbId":2011,"seriesType":"standard","alternateTitles":[{"title":"Echo Ridge"}]}
		]`)
		srv := sonarr(t, seriesJSON, &mode)
		st := openStore(t)

		c := New(st, srv.URL, testKey)
		if err := c.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		c2 := New(st, srv.URL, testKey)
		if err := c2.Load(ctx); err != nil {
			t.Fatal(err)
		}

		for name, m := range map[string]*Matcher{"refresh": c.Matcher(), "reload": c2.Matcher()} {
			titles2011 := m.TitlesFor(2011)
			for _, want := range []string{" echo ridge 2010 ", " echo ridge "} {
				if !slices.Contains(titles2011, want) {
					t.Errorf("%s: TitlesFor(2011) = %q, missing %q", name, titles2011, want)
				}
			}
			if se, ok := m.Match(keysFor("Echo Ridge", "")); !ok || se.TVDBID != 2010 {
				t.Errorf("%s: Match(Echo Ridge) = (%d, %v), want 2010 (main title)", name, se.TVDBID, ok)
			}
			if se, ok := m.Match(keysFor("Echo Ridge 2010", "")); !ok || se.TVDBID != 2011 {
				t.Errorf("%s: Match(Echo Ridge 2010) = (%d, %v), want 2011", name, se.TVDBID, ok)
			}
		}
	})
}
