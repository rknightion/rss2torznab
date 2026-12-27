package search_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
	"github.com/rknightion/rss2torznab/internal/store"
)

const (
	std   = model.FormStandard
	daily = model.FormDaily
	pack  = model.FormPack
	one   = model.FormOneOff
)

var I = searchtest.I

// testTypes is the site-type mapping a deployment would configure.
var testTypes = map[string]int{
	"SD": search.CatSD, "SD Pack": search.CatSD,
	"HD720p": search.CatHD, "HD720p Pack": search.CatHD, "HD1080p": search.CatHD, "HD1080p Pack": search.CatHD,
	"HD2160p": search.CatUHD, "HD2160p Pack": search.CatUHD,
}

type countingRenderer struct {
	searchtest.Renderer
	calls []int64
	fail  func(model.Release) bool
}

func (r *countingRenderer) Render(rel model.Release, k model.Keys, form model.FormSet, name string) (string, bool) {
	r.calls = append(r.calls, rel.TorrentID)
	if r.fail != nil && r.fail(rel) {
		return "", false
	}
	return r.Renderer.Render(rel, k, form, name)
}

func newSearcher(t *testing.T, cat search.Catalogue, opts search.Options, specs ...searchtest.Spec) *search.Searcher {
	t.Helper()
	return newSearcherWithRenderer(t, searchtest.Renderer{}, cat, opts, specs...)
}

func newSearcherWithRenderer(t *testing.T, rend search.Renderer, cat search.Catalogue, opts search.Options, specs ...searchtest.Spec) *search.Searcher {
	t.Helper()
	st := searchtest.Open(t)
	searchtest.Seed(t, st, specs...)
	if opts.TypeCategories == nil {
		opts.TypeCategories = testTypes
	}
	if opts.CountryTags == nil {
		opts.CountryTags = []string{"AU", "NZ", "CA"}
	}
	return search.New(st, searchtest.Fold, rend, cat, opts)
}

func do(t *testing.T, s *search.Searcher, p search.Params) search.Result {
	t.Helper()
	if p.Limit == 0 {
		p.Limit = 100
	}
	if p.T == "" {
		p.T = "search"
	}
	r, err := s.Do(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func brief(r search.Result) []string {
	var out []string
	for _, it := range r.Items {
		out = append(out, fmt.Sprintf("%d:%s", it.Release.TorrentID, it.FormName()))
	}
	return out
}

func ep(t *testing.T, s string) *search.Episode {
	t.Helper()
	e, err := search.ParseEp(s)
	if err != nil {
		t.Fatal(err)
	}
	return &e
}

func titles(r search.Result) []string {
	var out []string
	for _, it := range r.Items {
		out = append(out, it.Title)
	}
	return out
}

func i64(n int64) *int64 { return &n }

// shapeData: one release per shape.
var shapeData = []searchtest.Spec{
	{ID: 1, Name: "alpha show", Season: I(1), Ep: I(2), Forms: std},
	{ID: 2, Name: "beta daily", Season: I(3), Ep: I(4), Air: "2026-11-29", Forms: std | daily},
	{ID: 3, Name: "gamma pack", Type: "HD1080p Pack", Season: I(1), Pack: true, Forms: pack},
	{ID: 4, Name: "delta special", Year: I(2025), Forms: one},
	{ID: 5, Name: "epsilon", EpTitle: "the long night", Season: I(2), Ep: I(9), Forms: std},
}

func TestRequestShapes(t *testing.T) {
	cat := searchtest.Catalogue{Series: []store.Series{
		{TVDBID: 77, Title: "Alpha Show", SeriesType: "standard", TitlesFold: []string{" alpha show "}},
		{TVDBID: 78, Title: "Beta Daily", SeriesType: "daily", TitlesFold: []string{" beta daily "}},
	}}
	rows := []struct {
		name string
		cat  search.Catalogue
		p    search.Params
		want []string
	}{
		{"search no q is RSS: every form, newest first", nil, search.Params{T: "search"},
			[]string{"5:standard", "4:oneoff", "3:pack", "2:standard", "2:daily", "1:standard"}},
		{"search q: first form only", nil, search.Params{T: "search", Q: "beta"}, []string{"2:standard"}},
		{"search q matches episode title", nil, search.Params{T: "search", Q: "long night"}, []string{"5:standard"}},
		{"tvsearch q does not match episode title", nil, search.Params{T: "tvsearch", Q: "long night"}, nil},
		{"tvsearch no q is RSS", nil, search.Params{T: "tvsearch"},
			[]string{"5:standard", "4:oneoff", "3:pack", "2:standard", "2:daily", "1:standard"}},
		{"season and numeric ep: standard", nil, search.Params{T: "tvsearch", Q: "beta", Season: I(3), Ep: ep(t, "4")}, []string{"2:standard"}},
		{"season year and MM/DD: daily", nil, search.Params{T: "tvsearch", Q: "beta", Season: I(2026), Ep: ep(t, "11/29")}, []string{"2:daily"}},
		{"season N: pack for a pack", nil, search.Params{T: "tvsearch", Q: "gamma", Season: I(1)}, []string{"3:pack"}},
		{"season N: standard for an episode", nil, search.Params{T: "tvsearch", Q: "alpha", Season: I(1)}, []string{"1:standard"}},
		{"season year alone: daily", nil, search.Params{T: "tvsearch", Q: "beta", Season: I(2026)}, []string{"2:daily"}},
		{"tvdbid with catalogue, standard series", cat, search.Params{T: "tvsearch", TVDBID: i64(77), Season: I(1), Ep: ep(t, "2")}, []string{"1:standard"}},
		{"tvdbid with catalogue, daily series with no season", cat, search.Params{T: "tvsearch", TVDBID: i64(78)}, []string{"2:daily"}},
		{"tvdbid, daily series, standard request keeps standard", cat, search.Params{T: "tvsearch", TVDBID: i64(78), Season: I(3), Ep: ep(t, "4")}, []string{"2:standard"}},
		{"tvdbid unknown returns nothing", cat, search.Params{T: "tvsearch", TVDBID: i64(999)}, nil},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			s := newSearcher(t, r.cat, search.Options{}, shapeData...)
			res := do(t, s, r.p)
			if got := brief(res); !slices.Equal(got, r.want) {
				t.Fatalf("items %v, want %v", got, r.want)
			}
			if res.Total != len(r.want) {
				t.Fatalf("total %d, want %d", res.Total, len(r.want))
			}
		})
	}
}

func TestDailyRequestMatchesAirDate(t *testing.T) {
	s := newSearcher(t, nil, search.Options{},
		searchtest.Spec{ID: 1, Name: "harbour lane", Season: I(55), Ep: I(218), Air: "2026-11-29", Forms: std | daily},
		searchtest.Spec{ID: 2, Name: "harbour lane", Season: I(55), Ep: I(217), Air: "2026-11-28", Forms: std | daily})
	res := do(t, s, search.Params{T: "tvsearch", Q: "harbour lane", Season: I(2026), Ep: ep(t, "11/29")})
	if len(res.Items) != 1 || res.Items[0].Form != daily || !strings.Contains(res.Items[0].Title, "2026.11.29") || res.Items[0].Release.TorrentID != 1 {
		t.Fatalf("got %v %v", brief(res), titles(res))
	}
	if got := res.Items[0].GUID(); got != "rss2torznab-1-daily" {
		t.Fatalf("guid %s", got)
	}
}

func TestNameEchoOnlyForCatalogueMatches(t *testing.T) {
	cat := searchtest.Catalogue{Series: []store.Series{
		{TVDBID: 1, Title: "Gardeners' World", SeriesType: "standard", TitlesFold: []string{" gardeners world "}},
		{TVDBID: 2, Title: "Big Brother", SeriesType: "standard", TitlesFold: []string{" big brother "}},
	}}
	s := newSearcher(t, cat, search.Options{},
		searchtest.Spec{ID: 1, Name: "gardeners world", Season: I(58), Ep: I(30), Forms: std},
		searchtest.Spec{ID: 2, Name: "celebrity big brother", Season: I(20), Ep: I(3), Forms: std})
	res := do(t, s, search.Params{Q: "Gardeners World"})
	if len(res.Items) != 1 || !strings.HasPrefix(res.Items[0].Title, "Gardeners'.World.S58E30") {
		t.Fatalf("no echo: %v", titles(res))
	}
	res = do(t, s, search.Params{Q: "Big Brother"})
	if len(res.Items) != 1 || !strings.HasPrefix(res.Items[0].Title, "Celebrity.Big.Brother.S20E03") {
		t.Fatalf("Celebrity Big Brother must match the query but keep its derived name: %v", titles(res))
	}
}

func TestPagingByItemsAcrossTwins(t *testing.T) {
	var specs []searchtest.Spec
	for id := int64(1); id <= 7; id++ {
		specs = append(specs, searchtest.Spec{ID: id, Name: "twin show", Season: I(1), Ep: I(int(id)), Air: fmt.Sprintf("2026-11-%02d", id), Forms: std | daily})
	}
	specs = append(specs, searchtest.Spec{ID: 8, Name: "single show", Season: I(1), Ep: I(1), Forms: std})
	s := newSearcher(t, nil, search.Options{}, specs...)
	for name, c := range map[string]struct {
		p    search.Params
		want int
	}{
		"rss":  {search.Params{T: "search"}, 15},
		"text": {search.Params{T: "search", Q: "show"}, 8}, // a text search serves one form per release
	} {
		p, want := c.p, c.want
		t.Run(name, func(t *testing.T) {
			var all []string
			for off := 0; off < want+3; off += 4 {
				q := p
				q.Offset, q.Limit = off, 4
				res := do(t, s, q)
				wantPage := min(4, max(0, want-off))
				if len(res.Items) != wantPage {
					t.Fatalf("offset %d: %d items, want %d", off, len(res.Items), wantPage)
				}
				if res.Total != want || res.Offset != off {
					t.Fatalf("offset %d: total %d offset %d", off, res.Total, res.Offset)
				}
				all = append(all, brief(res)...)
			}
			seen := map[string]bool{}
			for _, g := range all {
				if seen[g] {
					t.Fatalf("%s repeated in %v", g, all)
				}
				seen[g] = true
			}
			if len(all) != want {
				t.Fatalf("collected %d items, want %d", len(all), want)
			}
		})
	}
}

func TestLimitIsClamped(t *testing.T) {
	var specs []searchtest.Spec
	for id := int64(1); id <= 120; id++ {
		specs = append(specs, searchtest.Spec{ID: id, Name: "bulk show", Season: I(1), Ep: I(int(id)), Forms: std})
	}
	s := newSearcher(t, nil, search.Options{}, specs...)
	res := do(t, s, search.Params{Q: "bulk", Limit: 500})
	if len(res.Items) != 100 || res.Total != 120 {
		t.Fatalf("%d items, total %d", len(res.Items), res.Total)
	}
}

func TestExcludedCategoryNeverShortensAPage(t *testing.T) {
	var specs []searchtest.Spec
	for id := int64(1); id <= 10; id++ {
		c := 1
		if id%2 == 0 {
			c = 44
		}
		specs = append(specs, searchtest.Spec{ID: id, Name: "mixed show", CatID: I(c), Season: I(1), Ep: I(int(id)), Forms: std})
	}
	s := newSearcher(t, nil, search.Options{ExcludeCategoryIDs: []int{44}}, specs...)
	for _, p := range []search.Params{{T: "search", Limit: 3}, {T: "search", Q: "mixed", Limit: 3}} {
		res := do(t, s, p)
		if len(res.Items) != 3 || res.Total != 5 {
			t.Fatalf("%+v: %d items, total %d", p, len(res.Items), res.Total)
		}
		for _, it := range res.Items {
			if *it.Release.CategoryID == 44 {
				t.Fatal("excluded category served")
			}
		}
	}
}

func TestCategoriesAndExcludedTypes(t *testing.T) {
	s := newSearcher(t, nil, search.Options{ExcludeTypes: []string{"Radio"}},
		searchtest.Spec{ID: 1, Name: "sd show", Type: "SD", Season: I(1), Ep: I(1), Forms: std},
		searchtest.Spec{ID: 2, Name: "hd show", Type: "HD720p", Season: I(1), Ep: I(1), Forms: std},
		searchtest.Spec{ID: 3, Name: "uhd show", Type: "HD2160p Pack", Season: I(1), Pack: true, Forms: pack},
		searchtest.Spec{ID: 4, Name: "radio show", Type: "Radio", Season: I(1), Ep: I(1), Forms: std},
		searchtest.Spec{ID: 5, Name: "film", Type: "Movies HD", Forms: one, Year: I(2020)},
		searchtest.Spec{ID: 6, Name: "gone show", Type: "SD", Season: I(1), Ep: I(1), Forms: std, Gone: true})
	for cats, want := range map[string][]string{
		"":          {"3:pack", "2:standard", "1:standard"},
		"5000":      {"3:pack", "2:standard", "1:standard"},
		"5030":      {"1:standard"},
		"5040":      {"2:standard"},
		"5030,5045": {"3:pack", "1:standard"},
		"2000":      nil,
		"5030,abc":  {"1:standard"},
	} {
		res := do(t, s, search.Params{T: "tvsearch", Cats: search.ParseCats(cats)})
		if got := brief(res); !slices.Equal(got, want) {
			t.Errorf("cat=%q: %v, want %v", cats, got, want)
		}
	}
}

func TestCustomTypeLabelIsServed(t *testing.T) {
	s := newSearcher(t, nil, search.Options{TypeCategories: map[string]int{"HD-1080": search.CatHD, "SD-480": search.CatSD}},
		searchtest.Spec{ID: 1, Name: "custom show", Type: "HD-1080", Season: I(1), Ep: I(1), Forms: std},
		searchtest.Spec{ID: 2, Name: "other show", Type: "SD-480", Season: I(1), Ep: I(1), Forms: std},
		searchtest.Spec{ID: 3, Name: "unmapped show", Type: "HD1080p", Season: I(1), Ep: I(1), Forms: std})
	for cats, want := range map[string][]string{
		"5040": {"1:standard"},
		"5030": {"2:standard"},
		"":     {"2:standard", "1:standard"},
	} {
		res := do(t, s, search.Params{T: "tvsearch", Cats: search.ParseCats(cats)})
		if got := brief(res); !slices.Equal(got, want) {
			t.Errorf("cat=%q: %v, want %v", cats, got, want)
		}
	}
	if c, ok := s.CategoryOf("HD-1080"); !ok || c != search.CatHD {
		t.Errorf("CategoryOf(HD-1080) = %d, %v", c, ok)
	}
	if _, ok := s.CategoryOf("HD1080p"); ok {
		t.Error("CategoryOf served a type the deployment did not map")
	}
}

func TestCatalogueMatching(t *testing.T) {
	t.Run("country-tagged release never matches a year-qualified catalogue title", func(t *testing.T) {
		cat := searchtest.Catalogue{Series: []store.Series{
			{TVDBID: 5, Title: "Utopia (2014)", SeriesType: "daily", TitlesFold: []string{" utopia 2014 ", " utopia "}},
		}}
		s := newSearcher(t, cat, search.Options{},
			searchtest.Spec{ID: 1, Name: "utopia", Country: "AU", Season: I(4), Ep: I(7), Air: "2026-11-01", Forms: std | daily},
			searchtest.Spec{ID: 2, Name: "utopia", Season: I(2), Ep: I(1), Air: "2014-01-01", Forms: std | daily})
		res := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(5)})
		if got := brief(res); !slices.Equal(got, []string{"2:daily"}) {
			t.Fatalf("tvdbid search: %v", got)
		}
		res = do(t, s, search.Params{T: "tvsearch", Q: "utopia", Season: I(4), Ep: ep(t, "7")})
		if got := brief(res); !slices.Equal(got, []string{"1:standard"}) || strings.Contains(res.Items[0].Title, "2014") {
			t.Fatalf("text search: %v %v", got, titles(res))
		}
	})
	t.Run("country-tagged release matches a catalogue title with that country", func(t *testing.T) {
		cat := searchtest.Catalogue{Series: []store.Series{
			{TVDBID: 6, Title: "Utopia (AU)", SeriesType: "standard", TitlesFold: []string{" utopia au "}},
		}}
		s := newSearcher(t, cat, search.Options{},
			searchtest.Spec{ID: 1, Name: "utopia", Country: "AU", Season: I(4), Ep: I(7), Forms: std},
			searchtest.Spec{ID: 2, Name: "utopia", Season: I(2), Ep: I(1), Forms: std})
		res := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(6)})
		if len(res.Items) != 1 || res.Items[0].Release.TorrentID != 1 || !strings.HasPrefix(res.Items[0].Title, "Utopia.(AU).S04E07") {
			t.Fatalf("got %v", titles(res))
		}
	})
	t.Run("ambiguous year-stripped name gives no match and no echo", func(t *testing.T) {
		cat := searchtest.Catalogue{Series: []store.Series{
			{TVDBID: 10, Title: "Name (2010)", SeriesType: "daily", TitlesFold: []string{" name 2010 ", " name "}},
			{TVDBID: 11, Title: "Name (2020)", SeriesType: "daily", TitlesFold: []string{" name 2020 ", " name "}},
		}}
		s := newSearcher(t, cat, search.Options{},
			searchtest.Spec{ID: 1, Name: "name", Season: I(1), Ep: I(1), Air: "2026-11-01", Forms: std | daily})
		res := do(t, s, search.Params{Q: "name"})
		if got := brief(res); !slices.Equal(got, []string{"1:standard"}) || res.Items[0].Title != "Name.S01E01.1080p.HDTV.h264-GRP" {
			t.Fatalf("got %v %v", got, titles(res))
		}
	})
	t.Run("a daily series release is served daily only", func(t *testing.T) {
		cat := searchtest.Catalogue{Series: []store.Series{
			{TVDBID: 8, Title: "Evening Soap", SeriesType: "daily", TitlesFold: []string{" evening soap "}},
		}}
		s := newSearcher(t, cat, search.Options{},
			searchtest.Spec{ID: 1, Name: "evening soap", Season: I(30), Ep: I(12), Air: "2026-11-28", Forms: std | daily})
		for _, p := range []search.Params{{T: "search", Q: "evening soap"}, {T: "search"}, {T: "tvsearch", TVDBID: i64(8)}} {
			res := do(t, s, p)
			if got := brief(res); !slices.Equal(got, []string{"1:daily"}) || res.Total != 1 {
				t.Fatalf("%+v: %v total %d", p, got, res.Total)
			}
		}
	})
}

func TestQualifiers(t *testing.T) {
	s := newSearcher(t, nil, search.Options{},
		searchtest.Spec{ID: 1, Name: "utopia", Season: I(1), Ep: I(1), Forms: std},
		searchtest.Spec{ID: 2, Name: "utopia", Year: I(2014), Season: I(1), Ep: I(2), Forms: std},
		searchtest.Spec{ID: 3, Name: "utopia", Year: I(2020), Season: I(1), Ep: I(3), Forms: std},
		searchtest.Spec{ID: 4, Name: "utopia", Country: "AU", Season: I(1), Ep: I(4), Forms: std},
		searchtest.Spec{ID: 5, Name: "utopia", Country: "NZ", Season: I(1), Ep: I(5), Forms: std},
		searchtest.Spec{ID: 6, Name: "1923", Season: I(1), Ep: I(6), Forms: std})
	for q, want := range map[string][]string{
		"Utopia":         {"5:standard", "4:standard", "3:standard", "2:standard", "1:standard"},
		"Utopia 2014":    {"4:standard", "5:standard", "2:standard", "1:standard"},
		"Utopia AU":      {"4:standard", "3:standard", "2:standard", "1:standard"},
		"Utopia 2020":    {"5:standard", "4:standard", "3:standard", "1:standard"},
		"Utopia AU 2014": {"4:standard", "2:standard", "1:standard"},
		"1923":           {"6:standard"},
		"the":            nil,
	} {
		got := brief(do(t, s, search.Params{Q: q}))
		slices.Sort(got)
		w := slices.Clone(want)
		slices.Sort(w)
		if !slices.Equal(got, w) {
			t.Errorf("q=%q: %v, want %v", q, got, w)
		}
	}
}

func TestImportedTVDBFoundWithoutCatalogue(t *testing.T) {
	s := newSearcher(t, nil, search.Options{},
		searchtest.Spec{ID: 1, Name: "imported show", Season: I(1), Ep: I(1), Forms: std, Imported: true, TVDB: 4242},
		searchtest.Spec{ID: 2, Name: "other show", Season: I(1), Ep: I(1), Forms: std, Imported: true, TVDB: 1})
	res := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(4242)})
	if got := brief(res); !slices.Equal(got, []string{"1:standard"}) {
		t.Fatalf("got %v", got)
	}
}

func TestUnrenderableReleaseIsServedAsRawText(t *testing.T) {
	s := newSearcher(t, nil, search.Options{},
		searchtest.Spec{ID: 1, Name: "mystery thing"})
	res := do(t, s, search.Params{Q: "mystery"})
	if len(res.Items) != 1 || res.Items[0].Form != 0 || res.Items[0].Title != "mystery thing raw 1" || res.Items[0].GUID() != "rss2torznab-1" {
		t.Fatalf("got %+v", res.Items)
	}
}

func TestParseEp(t *testing.T) {
	for in, want := range map[string]search.Episode{
		"4": {Number: 4}, "11/29": {Month: 11, Day: 29, IsDate: true}, "0": {},
	} {
		got, err := search.ParseEp(in)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "x", "-1", "13/01", "11/32", "1/2/3", "11/", "4e"} {
		if _, err := search.ParseEp(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Every q word becomes an AND'd LIKE term, and SQLite caps expression depth, so a long q must be
// cut down rather than reach SQL whole.
func TestLongQueryIsBounded(t *testing.T) {
	s := newSearcher(t, nil, search.Options{},
		searchtest.Spec{ID: 1, Name: "alpha show", Season: I(1), Ep: I(1), Forms: std})
	var distinct []string
	for i := range 3000 {
		distinct = append(distinct, fmt.Sprintf("w%d", i))
	}
	if r := do(t, s, search.Params{Q: strings.Join(distinct, " ")}); len(r.Items) != 0 {
		t.Errorf("distinct words: %v, want none", brief(r))
	}
	// Repeated words add nothing, so they are dropped rather than counted against the cap.
	r := do(t, s, search.Params{Q: strings.Repeat("alpha show ", 3000)})
	if got := brief(r); !slices.Equal(got, []string{"1:standard"}) {
		t.Errorf("repeated words: %v, want [1:standard]", got)
	}
}

func itemIDs(r search.Result) []int64 {
	ids := make([]int64, len(r.Items))
	for i, it := range r.Items {
		ids[i] = it.Release.TorrentID
	}
	return ids
}

func TestNonRSSSearchRendersOnlyReturnedPage(t *testing.T) {
	var specs []searchtest.Spec
	for id := int64(1); id <= 250; id++ {
		specs = append(specs, searchtest.Spec{ID: id, Name: "bulk show", Season: I(1), Ep: I(int(id)), Forms: std})
	}
	rend := &countingRenderer{}
	s := newSearcherWithRenderer(t, rend, nil, search.Options{}, specs...)

	for _, c := range []struct {
		offset  int
		wantLen int
	}{
		{0, 100},
		{100, 100},
		{200, 50},
		{300, 0},
	} {
		rend.calls = nil
		res := do(t, s, search.Params{T: "search", Q: "bulk", Offset: c.offset, Limit: 100})
		if len(res.Items) != c.wantLen || res.Total != 250 {
			t.Fatalf("offset %d: len=%d total=%d, want len=%d total=250", c.offset, len(res.Items), res.Total, c.wantLen)
		}
		if !slices.Equal(rend.calls, itemIDs(res)) {
			t.Fatalf("offset %d: Render called for %v, want %v", c.offset, rend.calls, itemIDs(res))
		}
	}

	// Country-rejected hits under acceptTVDB and off-page matches must not be rendered either.
	cat := searchtest.Catalogue{Series: []store.Series{
		{TVDBID: 5, Title: "Utopia (2014)", SeriesType: "standard", TitlesFold: []string{" utopia 2014 ", " utopia "}},
	}}
	var tvdbSpecs []searchtest.Spec
	for id := int64(1); id <= 10; id++ {
		tvdbSpecs = append(tvdbSpecs, searchtest.Spec{ID: id, Name: "utopia", Season: I(1), Ep: I(int(id)), Forms: std})
	}
	for id := int64(11); id <= 15; id++ {
		tvdbSpecs = append(tvdbSpecs, searchtest.Spec{ID: id, Name: "utopia", Country: "AU", Season: I(1), Ep: I(int(id)), Forms: std})
	}
	rend.calls = nil
	tvdbS := newSearcherWithRenderer(t, rend, cat, search.Options{}, tvdbSpecs...)
	res := do(t, tvdbS, search.Params{T: "tvsearch", TVDBID: i64(5), Offset: 2, Limit: 3})
	if res.Total != 10 || !slices.Equal(itemIDs(res), []int64{8, 7, 6}) {
		t.Fatalf("tvdb page: total=%d ids=%v", res.Total, itemIDs(res))
	}
	if !slices.Equal(rend.calls, []int64{8, 7, 6}) {
		t.Fatalf("tvdb Render calls=%v, want [8 7 6]", rend.calls)
	}
}

func TestNonRSSRenderFailureServesRawTitleWithSameGUID(t *testing.T) {
	rend := &countingRenderer{
		fail: func(rel model.Release) bool {
			return rel.TorrentID == 1 || rel.TorrentID == 2 || rel.TorrentID == 4
		},
	}
	s := newSearcherWithRenderer(t, rend, nil, search.Options{},
		searchtest.Spec{ID: 1, Name: "render fail", Season: I(1), Ep: I(1), Forms: std},
		searchtest.Spec{ID: 2, Name: "render fail", Season: I(1), Ep: I(2), Air: "2026-11-29", Forms: std | daily},
		searchtest.Spec{ID: 3, Name: "render fail", Season: I(1), Ep: I(3), Forms: std},
		searchtest.Spec{ID: 4, Name: "render fail", Season: I(1), Ep: I(4), Forms: std},
	)

	// Off-page failures stay counted in Total and do not invoke Render.
	rend.calls = nil
	p0 := do(t, s, search.Params{T: "search", Q: "render fail", Offset: 0, Limit: 2})
	if p0.Total != 4 || !slices.Equal(rend.calls, []int64{4, 3}) {
		t.Fatalf("page 0: total=%d calls=%v", p0.Total, rend.calls)
	}
	if p0.Items[0].Form != 0 || p0.Items[0].FormName() != "standard" || p0.Items[0].Title != "render fail raw 4" || p0.Items[0].GUID() != "rss2torznab-4" {
		t.Fatalf("failed on-page item: %+v guid=%s", p0.Items[0], p0.Items[0].GUID())
	}
	if p0.Items[1].Form != std || p0.Items[1].Title != "Render.Fail.S01E03.1080p.HDTV.h264-GRP" {
		t.Fatalf("ok on-page item: %+v", p0.Items[1])
	}

	// Second page surfaces ID 1 with raw title, form 0 and plain GUID.
	rend.calls = nil
	p1 := do(t, s, search.Params{T: "search", Q: "render fail", Offset: 2, Limit: 2})
	if p1.Total != 4 || !slices.Equal(rend.calls, []int64{2, 1}) {
		t.Fatalf("page 1: total=%d calls=%v", p1.Total, rend.calls)
	}
	if p1.Items[1].Form != 0 || p1.Items[1].Title != "render fail raw 1" || p1.Items[1].GUID() != "rss2torznab-1" {
		t.Fatalf("failed standard item: %+v guid=%s", p1.Items[1], p1.Items[1].GUID())
	}

	// A date search selects FormDaily (not firstForm), and a failed render still falls back to
	// form 0 with the plain GUID rather than a -daily suffix.
	rend.calls = nil
	dres := do(t, s, search.Params{T: "tvsearch", Q: "render fail", Season: I(2026), Ep: ep(t, "11/29")})
	if len(dres.Items) != 1 || dres.Total != 1 || !slices.Equal(rend.calls, []int64{2}) {
		t.Fatalf("date search: len=%d total=%d calls=%v", len(dres.Items), dres.Total, rend.calls)
	}
	if it := dres.Items[0]; it.Form != 0 || it.FormName() != "standard" || it.Title != "render fail raw 2" || it.GUID() != "rss2torznab-2" {
		t.Fatalf("failed daily item: %+v guid=%s", it, it.GUID())
	}
}

func TestIDMatchEchoesSeriesTitleAndType(t *testing.T) {
	series := []store.Series{
		{TVDBID: 1001, Title: "Harbour Lights", SeriesType: "daily", TitlesFold: []string{" harbour lights "}},
		{TVDBID: 1003, TMDBID: 555, Title: "Still Water", SeriesType: "standard", TitlesFold: []string{" still water "}},
		{TVDBID: 1004, TMDBID: 556, Title: "Daily Chronicle", SeriesType: "daily", TitlesFold: []string{" daily chronicle "}},
		{TVDBID: 1005, Title: "Canonical Alias", SeriesType: "daily", TitlesFold: []string{" colliding name "}},
	}
	m := catalogue.NewMatcher(series)
	catalogues := map[string]search.Catalogue{
		"live": searchtest.Live{M: func() *catalogue.Matcher { return m }},
		"fake": searchtest.Catalogue{Series: series},
	}

	for name, cat := range catalogues {
		t.Run(name, func(t *testing.T) {
			s := newSearcher(t, cat, search.Options{},
				// 1: TMDB-resolved TVDB 1003 ("Still Water", standard) whose raw name collides with 1001 ("Harbour Lights", daily).
				searchtest.Spec{ID: 1, Name: "harbour lights", Season: I(1), Ep: I(1), Air: "2026-11-29", Forms: std | daily, TVDB: 1003, TMDB: 555},
				// 2: TMDB 556 ("Daily Chronicle", daily) before refresh (TVDB nil) whose raw name matches nothing.
				searchtest.Spec{ID: 2, Name: "completely unrelated", Season: I(1), Ep: I(2), Air: "2026-11-29", Forms: std | daily, TMDB: 556},
				// 3: Imported TVDB 9999 (not in catalogue) whose raw name matches 1005 ("Canonical Alias", daily).
				searchtest.Spec{ID: 3, Name: "colliding name", Season: I(1), Ep: I(3), Air: "2026-11-29", Forms: std | daily, Imported: true, TVDB: 9999},
			)

			// tvdbid=1003 must echo Still Water and pick standard (not Harbour Lights or daily).
			res := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(1003)})
			if len(res.Items) != 1 || res.Items[0].Form != std || !strings.HasPrefix(res.Items[0].Title, "Still.Water.S01E01") {
				t.Fatalf("tvdbid=1003: got %v %v", brief(res), titles(res))
			}

			// tvdbid=1001 must not return release 1 (assigned to 1003) even though its name matches 1001.
			if other := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(1001)}); len(other.Items) != 0 || other.Total != 0 {
				t.Fatalf("tvdbid=1001 returned %v %v, want none", brief(other), titles(other))
			}
			// tvdbid=1005 must not return release 3 (imported with 9999) even though its name matches 1005.
			if imported := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(1005)}); len(imported.Items) != 0 || imported.Total != 0 {
				t.Fatalf("tvdbid=1005 returned %v %v, want none", brief(imported), titles(imported))
			}

			// RSS must likewise resolve release 1 to Still Water (standard), release 2 to Daily Chronicle (daily),
			// and keep release 3 untyped with its own derived name (never Canonical Alias).
			rss := do(t, s, search.Params{T: "search"})
			if got := brief(rss); !slices.Equal(got, []string{"3:standard", "3:daily", "2:daily", "1:standard"}) {
				t.Fatalf("rss forms = %v, want [3:standard 3:daily 2:daily 1:standard]", got)
			}
			gotTitles := titles(rss)
			if !strings.HasPrefix(gotTitles[0], "Colliding.Name.S01E03") ||
				!strings.HasPrefix(gotTitles[1], "Colliding.Name.2026.11.29") ||
				!strings.HasPrefix(gotTitles[2], "Daily.Chronicle.2026.11.29") ||
				!strings.HasPrefix(gotTitles[3], "Still.Water.S01E01") {
				t.Fatalf("rss titles = %v", gotTitles)
			}
		})
	}
}

func TestTVDBSearchRejectsDifferentTVDBID(t *testing.T) {
	series := []store.Series{
		{TVDBID: 1001, Title: "Harbour Lights", SeriesType: "daily", TitlesFold: []string{" harbour lights "}},
		{TVDBID: 1002, Title: "Harbour Lights (AU)", SeriesType: "standard", TitlesFold: []string{" harbour lights au "}},
		{TVDBID: 1003, Title: "Still Water", SeriesType: "standard", TitlesFold: []string{" still water "}},
	}
	m := catalogue.NewMatcher(series)
	catalogues := map[string]search.Catalogue{
		"live": searchtest.Live{M: func() *catalogue.Matcher { return m }},
		"fake": searchtest.Catalogue{Series: series},
	}

	for name, cat := range catalogues {
		t.Run(name, func(t *testing.T) {
			s := newSearcher(t, cat, search.Options{},
				// 1: unassigned release matching 1001 by folded title.
				searchtest.Spec{ID: 1, Name: "harbour lights", Season: I(1), Ep: I(1), Air: "2026-11-28", Forms: std | daily},
				// 2: release assigned to 1003 whose folded title collides with 1001.
				searchtest.Spec{ID: 2, Name: "harbour lights", Season: I(1), Ep: I(2), Air: "2026-11-29", Forms: std | daily, TVDB: 1003},
				// 3: unassigned country-tagged release matching 1002 by title+country.
				searchtest.Spec{ID: 3, Name: "harbour lights", Country: "AU", Season: I(1), Ep: I(3), Forms: std},
				// 4: country-tagged release assigned to 1003 whose title+country collides with 1002.
				searchtest.Spec{ID: 4, Name: "harbour lights", Country: "AU", Season: I(1), Ep: I(4), Forms: std, TVDB: 1003},
			)

			res1001 := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(1001)})
			if got := brief(res1001); !slices.Equal(got, []string{"1:daily"}) {
				t.Fatalf("tvdbid=1001: got %v (%v), want [1:daily]", got, titles(res1001))
			}

			res1002 := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(1002)})
			if got := brief(res1002); !slices.Equal(got, []string{"3:standard"}) {
				t.Fatalf("tvdbid=1002: got %v (%v), want [3:standard]", got, titles(res1002))
			}
		})
	}
}

func TestSearchPreservesInternalFlag(t *testing.T) {
	yes, no := true, false
	s := newSearcher(t, nil, search.Options{},
		searchtest.Spec{ID: 1, Name: "flag show", Season: I(1), Ep: I(1), Forms: std, Imported: true, Internal: &yes},
		searchtest.Spec{ID: 2, Name: "flag show", Season: I(1), Ep: I(2), Forms: std, Imported: true, Internal: &no},
		searchtest.Spec{ID: 3, Name: "flag show", Season: I(1), Ep: I(3), Forms: std},
	)
	res := do(t, s, search.Params{T: "tvsearch", Q: "flag show"})
	if len(res.Items) != 3 {
		t.Fatalf("got %d items, want 3", len(res.Items))
	}
	got := map[int64]*bool{}
	for _, it := range res.Items {
		got[it.Release.TorrentID] = it.Release.Internal
	}
	if got[1] == nil || !*got[1] {
		t.Errorf("id 1 internal = %v, want true", got[1])
	}
	if got[2] == nil || *got[2] {
		t.Errorf("id 2 internal = %v, want false", got[2])
	}
	if got[3] != nil {
		t.Errorf("id 3 internal = %v, want nil", got[3])
	}
}

type formFailRenderer struct {
	searchtest.Renderer
	fail func(model.Release, model.FormSet) bool
}

func (r formFailRenderer) Render(rel model.Release, k model.Keys, form model.FormSet, name string) (string, bool) {
	if r.fail != nil && r.fail(rel, form) {
		return "", false
	}
	return r.Renderer.Render(rel, k, form, name)
}

func TestRSSRenderFailureNeverEmitsDuplicateGUIDs(t *testing.T) {
	rend := formFailRenderer{
		fail: func(rel model.Release, form model.FormSet) bool {
			switch rel.TorrentID {
			case 1, 3:
				return true // every form fails
			case 2:
				return form == daily // first form succeeds, second form fails
			default:
				return false
			}
		},
	}
	s := newSearcherWithRenderer(t, rend, nil, search.Options{},
		searchtest.Spec{ID: 1, Name: "both fail", Season: I(1), Ep: I(1), Air: "2026-11-28", Forms: std | daily},
		searchtest.Spec{ID: 2, Name: "second fails", Season: I(1), Ep: I(2), Air: "2026-11-29", Forms: std | daily},
		searchtest.Spec{ID: 3, Name: "dated fail", Air: "2026-11-30", Year: I(2026), Forms: daily | one},
	)

	res := do(t, s, search.Params{T: "search"})
	if len(res.Items) != 6 || res.Total != 6 {
		t.Fatalf("rss len=%d total=%d, want 6", len(res.Items), res.Total)
	}
	guids := map[string]bool{}
	for _, it := range res.Items {
		g := it.GUID()
		if guids[g] {
			t.Fatalf("duplicate guid %q in %+v", g, res.Items)
		}
		guids[g] = true
	}

	// Paging one item at a time across a multi-form release whose renders fail must also keep GUIDs unique.
	var paged []string
	for off := 0; off < 6; off++ {
		page := do(t, s, search.Params{T: "search", Offset: off, Limit: 1})
		if len(page.Items) != 1 {
			t.Fatalf("offset %d: len=%d, want 1", off, len(page.Items))
		}
		paged = append(paged, page.Items[0].GUID())
	}
	seen := map[string]bool{}
	for _, g := range paged {
		if seen[g] {
			t.Fatalf("duplicate paged guid %q in %v", g, paged)
		}
		seen[g] = true
	}
}
