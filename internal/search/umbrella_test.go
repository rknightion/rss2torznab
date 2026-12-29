package search_test

import (
	"slices"
	"testing"

	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
	"github.com/rknightion/rss2torznab/internal/store"
)

const ch5 = int64(123931)

func uep(t *testing.T, season, episode int, air, title string) store.UmbrellaEpisode {
	t.Helper()
	d, err := model.ParseDate(air)
	if err != nil {
		t.Fatal(err)
	}
	return store.UmbrellaEpisode{TVDBID: ch5, Season: season, Episode: episode, AirDate: d, Title: title}
}

func umbrellaCatalogue(t *testing.T) searchtest.Live {
	t.Helper()
	series := []store.Series{
		{TVDBID: ch5, Title: "Channel 5 (UK) Documentaries", SeriesType: "standard", TitlesFold: []string{" channel 5 uk documentaries ", " ch5 "}},
		{TVDBID: 77, Title: "Alpha Show", SeriesType: "standard", TitlesFold: []string{" alpha show "}},
	}
	m := catalogue.NewUmbrellaMatcher(series, []int64{ch5}, []store.UmbrellaEpisode{
		uep(t, 2026, 62, "2026-11-28", "Raising the Royals: The Nannies Who Changed the Monarchy"),
		uep(t, 2026, 63, "2026-11-29", "Secrets of the Lighthouse Keepers"),
		uep(t, 2025, 90, "2025-12-30", "Winter on the Moors"),
	})
	return searchtest.Live{M: func() *catalogue.Matcher { return m }}
}

var umbrellaData = []searchtest.Spec{
	{ID: 1, Name: "nannies who shaped the monarchy", Air: "2026-11-28", Forms: daily | one},
	{ID: 2, Name: "lighthouse keepers secrets", Air: "2026-11-29", Forms: daily | one},
	{ID: 3, Name: "alpha show", Season: I(1), Ep: I(2), Forms: std, TVDB: 77},
	{ID: 4, Name: "winter on the moors", Air: "2025-12-30", Forms: daily | one},
	{ID: 5, Name: "unrelated programme", Air: "2026-11-28", Forms: daily | one},
}

func TestUmbrellaSearch(t *testing.T) {
	cat := umbrellaCatalogue(t)
	rows := []struct {
		name   string
		p      search.Params
		want   []string
		titles []string
	}{
		{"tvdbid, season and episode", search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(2026), Ep: ep(t, "62")},
			[]string{"1:umbrella"}, []string{"Channel.5.UK.Documentaries.S2026E62.1080p.HDTV.h264-GRP"}},
		{"scene alias as q", search.Params{T: "tvsearch", Q: "CH5", Season: I(2026), Ep: ep(t, "62")},
			[]string{"1:umbrella"}, []string{"Channel.5.UK.Documentaries.S2026E62.1080p.HDTV.h264-GRP"}},
		{"series name as q", search.Params{T: "tvsearch", Q: "Channel 5 UK Documentaries", Season: I(2026), Ep: ep(t, "62")},
			[]string{"1:umbrella"}, []string{"Channel.5.UK.Documentaries.S2026E62.1080p.HDTV.h264-GRP"}},
		{"another episode", search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(2026), Ep: ep(t, "63")},
			[]string{"2:umbrella"}, []string{"Channel.5.UK.Documentaries.S2026E63.1080p.HDTV.h264-GRP"}},
		{"season only: every matched episode of that season, each with its own number", search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(2026)},
			[]string{"2:umbrella", "1:umbrella"}, []string{"Channel.5.UK.Documentaries.S2026E63.1080p.HDTV.h264-GRP", "Channel.5.UK.Documentaries.S2026E62.1080p.HDTV.h264-GRP"}},
		{"an episode with no matching release", search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(2026), Ep: ep(t, "99")}, nil, nil},
		{"no season: unchanged", search.Params{T: "tvsearch", TVDBID: i64(ch5)}, nil, nil},
		{"text search is not a tvsearch: unchanged", search.Params{T: "search", Q: "CH5", Season: I(2026), Ep: ep(t, "62")}, nil, nil},
		{"other series: unchanged", search.Params{T: "tvsearch", TVDBID: i64(77), Season: I(1), Ep: ep(t, "2")},
			[]string{"3:standard"}, []string{"Alpha.Show.S01E02.1080p.HDTV.h264-GRP"}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			s := newSearcher(t, cat, search.Options{}, umbrellaData...)
			res := do(t, s, r.p)
			if got := brief(res); !slices.Equal(got, r.want) {
				t.Fatalf("items %v, want %v", got, r.want)
			}
			if got := titles(res); !slices.Equal(got, r.titles) {
				t.Fatalf("titles %v, want %v", got, r.titles)
			}
			if res.Total != len(r.want) {
				t.Fatalf("total %d, want %d", res.Total, len(r.want))
			}
			for _, it := range res.Items {
				if it.Umbrella == nil {
					continue
				}
				if it.Release.TVDBID == nil || *it.Release.TVDBID != ch5 {
					t.Fatalf("umbrella item tvdb id %v", it.Release.TVDBID)
				}
				if it.Form != std {
					t.Fatalf("umbrella item form %v", it.Form)
				}
			}
		})
	}
}

func TestUmbrellaSeasonSearchReplacesOrdinaryItems(t *testing.T) {
	s := newSearcher(t, umbrellaCatalogue(t), search.Options{},
		searchtest.Spec{ID: 1, Name: "nannies who shaped the monarchy", Air: "2026-11-28", Forms: daily},
		searchtest.Spec{ID: 2, Name: "lighthouse keepers secrets", Air: "2026-11-29", Forms: daily, TVDB: ch5, Imported: true},
		searchtest.Spec{ID: 3, Name: "channel 5 uk documentaries", Air: "2026-11-28", Forms: daily, TVDB: ch5, Imported: true},
		searchtest.Spec{ID: 4, Name: "unrelated programme", Air: "2026-11-28", Forms: daily, TVDB: ch5, Imported: true},
	)
	p := search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(2026)}
	full := do(t, s, p)
	want := []string{"4:daily", "3:umbrella", "2:umbrella", "1:umbrella"}
	if got := brief(full); !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	if got := full.Items[2].Title; got != "Channel.5.UK.Documentaries.S2026E63.1080p.HDTV.h264-GRP" {
		t.Errorf("replacement title %q, want the umbrella episode title", got)
	}
	if full.Total != len(want) {
		t.Errorf("total %d, want %d", full.Total, len(want))
	}
	all := snapshotItems(full.Items)
	p.Limit = 1
	for off := 0; off <= len(want); off++ {
		p.Offset = off
		page := do(t, s, p)
		if page.Total != len(want) || page.Offset != off {
			t.Errorf("offset %d: total=%d, offset=%d; want total=%d, offset=%d", off, page.Total, page.Offset, len(want), off)
		}
		if got, wantPage := snapshotItems(page.Items), all[off:min(off+1, len(all))]; !slices.Equal(got, wantPage) {
			t.Errorf("offset %d: items %+v, want %+v", off, got, wantPage)
		}
	}
}

func TestUmbrellaNeedsTheUmbrellaCatalogue(t *testing.T) {
	plain := searchtest.Catalogue{Series: []store.Series{
		{TVDBID: ch5, Title: "Channel 5 (UK) Documentaries", SeriesType: "standard", TitlesFold: []string{" channel 5 uk documentaries ", " ch5 "}},
	}}
	s := newSearcher(t, plain, search.Options{}, umbrellaData...)
	if res := do(t, s, search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(2026), Ep: ep(t, "62")}); len(res.Items) != 0 {
		t.Fatalf("items %v", brief(res))
	}
}

func TestUmbrellaRSS(t *testing.T) {
	want := []string{"5:daily", "5:oneoff", "4:daily", "4:oneoff", "4:umbrella", "3:standard",
		"2:daily", "2:oneoff", "2:umbrella", "1:daily", "1:oneoff", "1:umbrella"}
	for _, typ := range []string{"search", "tvsearch"} {
		t.Run(typ, func(t *testing.T) {
			s := newSearcher(t, umbrellaCatalogue(t), search.Options{}, umbrellaData...)
			res := do(t, s, search.Params{T: typ})
			if got := brief(res); !slices.Equal(got, want) {
				t.Fatalf("items %v, want %v", got, want)
			}
			if res.Total != len(want) {
				t.Fatalf("total %d, want %d", res.Total, len(want))
			}
			byID := map[int64]string{}
			guids := map[string]bool{}
			for _, it := range res.Items {
				if guids[it.GUID()] {
					t.Fatalf("duplicate guid %s", it.GUID())
				}
				guids[it.GUID()] = true
				if it.Umbrella != nil {
					byID[it.Release.TorrentID] = it.Title
				}
			}
			if byID[4] != "Channel.5.UK.Documentaries.S2025E90.1080p.HDTV.h264-GRP" || byID[1] != "Channel.5.UK.Documentaries.S2026E62.1080p.HDTV.h264-GRP" {
				t.Fatalf("umbrella titles %v", byID)
			}
			if !guids["rss2torznab-1-umbrella-123931-S2026E62"] {
				t.Fatalf("guids %v", guids)
			}
			// Paging by emitted items: the pages join up to the whole list, and every page reports
			// the same total, including the page whose total is estimated from counts.
			var paged []string
			for off := 0; off < len(want); off += 5 {
				page := do(t, s, search.Params{T: typ, Offset: off, Limit: 5})
				if page.Total != len(want) {
					t.Fatalf("offset %d: total %d, want %d", off, page.Total, len(want))
				}
				paged = append(paged, brief(page)...)
			}
			if !slices.Equal(paged, want) {
				t.Fatalf("paged %v, want %v", paged, want)
			}
		})
	}
}

// An episode with scene numbers is served and found under them alone: Sonarr searches by them, refuses a
// result numbered otherwise, and reads a title's number as a scene number first.
func TestUmbrellaUsesSceneNumbers(t *testing.T) {
	const custody = int64(88)
	ep0 := func(season, episode, sceneSeason, sceneEpisode, day int, title string) store.UmbrellaEpisode {
		return store.UmbrellaEpisode{TVDBID: custody, Season: season, Episode: episode, SceneSeason: sceneSeason, SceneEpisode: sceneEpisode,
			AirDate: model.Date{Year: 2023, Month: 12, Day: day}, Title: title}
	}
	m := catalogue.NewUmbrellaMatcher(
		[]store.Series{{TVDBID: custody, Title: "Night Custody", SeriesType: "standard", TitlesFold: []string{" night custody "}}},
		[]int64{custody},
		[]store.UmbrellaEpisode{ep0(0, 18, 16, 2, 10, "The Prowler"), ep0(16, 2, 19, 1, 20, "Another Night"), ep0(0, 43, 0, 0, 28, "No Scene Number")})
	s := newSearcher(t, searchtest.Live{M: func() *catalogue.Matcher { return m }}, search.Options{},
		searchtest.Spec{ID: 1, Name: "night custody", Air: "2023-12-10", Forms: daily},
		searchtest.Spec{ID: 2, Name: "night custody", Air: "2023-12-20", Forms: daily},
		searchtest.Spec{ID: 3, Name: "night custody", Air: "2023-12-28", Forms: daily})
	const tail = ".1080p.HDTV.h264-GRP"
	for _, r := range []struct {
		name string
		p    search.Params
		want []string
	}{
		{"scene number", search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(16), Ep: ep(t, "2")}, []string{"Night.Custody.S16E02" + tail}},
		{"scene season", search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(19)}, []string{"Night.Custody.S19E01" + tail}},
		{"no scene number", search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(0)}, []string{"Night.Custody.S00E43" + tail}},
		{"rss", search.Params{T: "tvsearch"}, []string{"Night.Custody.S00E43" + tail, "Night.Custody.S19E01" + tail, "Night.Custody.S16E02" + tail}},
	} {
		res := do(t, s, r.p)
		if got := titles(res); !slices.Equal(got, r.want) {
			t.Errorf("%s: %v, want %v", r.name, got, r.want)
		}
		for _, it := range res.Items {
			if it.Umbrella.Title == "The Prowler" && it.GUID() != "rss2torznab-1-umbrella-88-S00E18" {
				t.Errorf("%s: guid %s", r.name, it.GUID())
			}
		}
	}
}

// A release named after an umbrella series is served only as the episode it matches: its own numbers
// are the broadcaster's, and Sonarr would read them as another episode.
func TestStrandIsServedOnlyAsItsEpisode(t *testing.T) {
	const custody = int64(88)
	m := catalogue.NewUmbrellaMatcher(
		[]store.Series{{TVDBID: custody, Title: "Night Custody", SeriesType: "standard", TitlesFold: []string{" night custody "}}},
		[]int64{custody},
		[]store.UmbrellaEpisode{{TVDBID: custody, Season: 0, Episode: 18, AirDate: model.Date{Year: 2023, Month: 12, Day: 10}, Title: "The Prowler"}})
	s := newSearcher(t, searchtest.Live{M: func() *catalogue.Matcher { return m }}, search.Options{},
		searchtest.Spec{ID: 1, Name: "night custody", Season: I(11), Ep: I(1), Air: "2023-12-10", Forms: std | daily, TVDB: custody},
		searchtest.Spec{ID: 2, Name: "night custody", Season: I(9), Pack: true, Forms: pack, TVDB: custody},
		searchtest.Spec{ID: 3, Name: "night custody", Air: "2022-01-01", Forms: daily, TVDB: custody})
	for _, r := range []struct {
		name string
		p    search.Params
		want []string
	}{
		{"its episode", search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(0), Ep: ep(t, "18")}, []string{"1:umbrella"}},
		{"its season", search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(0)}, []string{"1:umbrella"}},
		{"the broadcaster's number", search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(11), Ep: ep(t, "1")}, []string{"1:umbrella"}},
		{"the broadcaster's pack", search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(9)}, nil},
		{"rss", search.Params{T: "tvsearch"}, []string{"3:daily", "1:umbrella"}},
		{"rss page behind a suppressed pack", search.Params{T: "tvsearch", Offset: 1, Limit: 1}, []string{"1:umbrella"}},
	} {
		if got := brief(do(t, s, r.p)); !slices.Equal(got, r.want) {
			t.Errorf("%s: %v, want %v", r.name, got, r.want)
		}
	}
}

type itemSnapshot struct {
	id       int64
	title    string
	form     model.FormSet
	formName string
	guid     string
}

func snapshotItems(items []search.Item) []itemSnapshot {
	out := make([]itemSnapshot, len(items))
	for i, it := range items {
		out[i] = itemSnapshot{
			id:       it.Release.TorrentID,
			title:    it.Title,
			form:     it.Form,
			formName: it.FormName(),
			guid:     it.GUID(),
		}
	}
	return out
}

func assertPaginatedEquivalence(t *testing.T, s *search.Searcher, rend *countingRenderer, p search.Params, pageSize int, wantTotal int) {
	t.Helper()
	rend.calls = nil
	fullP := p
	fullP.Offset, fullP.Limit = 0, search.MaxLimit
	full := do(t, s, fullP)
	if full.Total != wantTotal || len(full.Items) != wantTotal {
		t.Fatalf("full query: len=%d total=%d, want %d", len(full.Items), full.Total, wantTotal)
	}

	var paged []itemSnapshot
	for off := 0; off < wantTotal+pageSize; off += pageSize {
		rend.calls = nil
		q := p
		q.Offset, q.Limit = off, pageSize
		page := do(t, s, q)
		if page.Total != wantTotal || page.Offset != off {
			t.Fatalf("offset %d: total=%d offset=%d, want total=%d", off, page.Total, page.Offset, wantTotal)
		}
		var wantRender []int64
		for _, it := range page.Items {
			if it.Umbrella == nil && it.Form != 0 {
				wantRender = append(wantRender, it.Release.TorrentID)
			}
		}
		if !slices.Equal(rend.calls, wantRender) {
			t.Fatalf("offset %d: Render called for %v, want %v", off, rend.calls, wantRender)
		}
		paged = append(paged, snapshotItems(page.Items)...)
	}
	if !slices.Equal(paged, snapshotItems(full.Items)) {
		t.Fatalf("paged items %+v != full items %+v", paged, snapshotItems(full.Items))
	}
}

func TestNonRSSPaginationAcrossTVDBStrandAndUmbrella(t *testing.T) {
	t.Run("acceptTVDB", func(t *testing.T) {
		cat := searchtest.Catalogue{Series: []store.Series{
			{TVDBID: 5, Title: "Utopia (2014)", SeriesType: "daily", TitlesFold: []string{" utopia 2014 ", " utopia "}},
		}}
		rend := &countingRenderer{}
		s := newSearcherWithRenderer(t, rend, cat, search.Options{},
			searchtest.Spec{ID: 1, Name: "utopia", Season: I(2), Ep: I(1), Air: "2014-01-01", Forms: std | daily},
			searchtest.Spec{ID: 2, Name: "utopia", Country: "AU", Season: I(4), Ep: I(7), Air: "2026-11-01", Forms: std | daily},
			searchtest.Spec{ID: 3, Name: "utopia", Season: I(2), Ep: I(2), Air: "2014-01-02", Forms: std | daily},
			searchtest.Spec{ID: 4, Name: "utopia", Season: I(2), Ep: I(3), Air: "2014-01-03", Forms: std | daily},
			searchtest.Spec{ID: 5, Name: "utopia au", Season: I(4), Ep: I(8), Forms: std, Imported: true, TVDB: 5},
			searchtest.Spec{ID: 6, Name: "utopia", Country: "NZ", Season: I(1), Ep: I(1), Air: "2026-11-02", Forms: std | daily},
			searchtest.Spec{ID: 7, Name: "utopia", Season: I(2), Ep: I(4), Air: "2014-01-04", Forms: std | daily},
		)
		assertPaginatedEquivalence(t, s, rend, search.Params{T: "tvsearch", TVDBID: i64(5)}, 2, 5)
	})

	t.Run("strand and umbrella", func(t *testing.T) {
		const custody = int64(88)
		m := catalogue.NewUmbrellaMatcher(
			[]store.Series{{TVDBID: custody, Title: "Night Custody", SeriesType: "standard", TitlesFold: []string{" night custody "}}},
			[]int64{custody},
			[]store.UmbrellaEpisode{
				{TVDBID: custody, Season: 2023, Episode: 1, AirDate: model.Date{Year: 2023, Month: 12, Day: 10}, Title: "Case One"},
				{TVDBID: custody, Season: 2023, Episode: 2, AirDate: model.Date{Year: 2023, Month: 12, Day: 11}, Title: "Case Two"},
				{TVDBID: custody, Season: 2023, Episode: 3, AirDate: model.Date{Year: 2023, Month: 12, Day: 12}, Title: "Case Three"},
			})
		rend := &countingRenderer{}
		s := newSearcherWithRenderer(t, rend, searchtest.Live{M: func() *catalogue.Matcher { return m }}, search.Options{},
			searchtest.Spec{ID: 1, Name: "night custody", Season: I(11), Ep: I(1), Air: "2023-12-10", Forms: std | daily, TVDB: custody},
			searchtest.Spec{ID: 2, Name: "night custody", Season: I(9), Pack: true, Forms: pack, TVDB: custody},
			searchtest.Spec{ID: 3, Name: "night custody", Air: "2022-01-01", Forms: daily, TVDB: custody},
			searchtest.Spec{ID: 4, Name: "night custody", Season: I(11), Ep: I(2), Air: "2023-12-11", Forms: std | daily, TVDB: custody},
			searchtest.Spec{ID: 5, Name: "case three", Air: "2023-12-12", Forms: daily | one},
			searchtest.Spec{ID: 6, Name: "night custody", Air: "2022-01-02", Forms: daily, TVDB: custody},
		)
		// tvdbid without season: exercises strand umbrella matches, suppressed pack, and unmatched daily fallbacks.
		assertPaginatedEquivalence(t, s, rend, search.Params{T: "tvsearch", TVDBID: i64(custody)}, 2, 4)
		// tvdbid with season: exercises strand umbrella matches plus umbrellaSearch appending non-strand episode 5.
		assertPaginatedEquivalence(t, s, rend, search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(2023)}, 2, 3)
	})
}

func TestUmbrellaCarriedIDOverridesStrand(t *testing.T) {
	const custody = int64(88)
	m := catalogue.NewUmbrellaMatcher(
		[]store.Series{
			{TVDBID: ch5, Title: "Channel 5 (UK) Documentaries", SeriesType: "standard", TitlesFold: []string{" channel 5 uk documentaries ", " ch5 "}},
			{TVDBID: custody, Title: "Night Custody", SeriesType: "standard", TitlesFold: []string{" night custody "}},
		},
		[]int64{ch5, custody},
		[]store.UmbrellaEpisode{
			{TVDBID: custody, Season: 0, Episode: 18, AirDate: model.Date{Year: 2023, Month: 12, Day: 10}, Title: "The Prowler"},
			uep(t, 2026, 61, "2023-12-20", "Night Custody Behind Bars"),
		},
	)
	s := newSearcher(t, searchtest.Live{M: func() *catalogue.Matcher { return m }}, search.Options{},
		// 1: carries ch5 (imported) but title starts with Night Custody (the other strand).
		searchtest.Spec{ID: 1, Name: "night custody", EpTitle: "the prowler", Season: I(11), Ep: I(1), Air: "2023-12-10", Forms: std | daily, TVDB: ch5, Imported: true},
		// 2: pack carrying ch5 whose title starts with Night Custody.
		searchtest.Spec{ID: 2, Name: "night custody", Season: I(9), Pack: true, Forms: pack, TVDB: ch5, Imported: true},
		// 3: carries ch5, title starts with Night Custody and matches ch5's own episode by name and date.
		searchtest.Spec{ID: 3, Name: "night custody behind bars", Air: "2023-12-20", Forms: daily, TVDB: ch5, Imported: true},
		// 4: carries custody itself, still behaves as a Night Custody strand.
		searchtest.Spec{ID: 4, Name: "night custody", EpTitle: "the prowler", Season: I(11), Ep: I(2), Air: "2023-12-10", Forms: std | daily, TVDB: custody, Imported: true},
	)
	for _, r := range []struct {
		name string
		p    search.Params
		want []string
	}{
		{"strand tvdbid does not steal release carrying another umbrella id", search.Params{T: "tvsearch", TVDBID: i64(custody), Season: I(0), Ep: ep(t, "18")}, []string{"4:umbrella"}},
		{"carried umbrella id keeps standard form and its own tvdb id", search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(11), Ep: ep(t, "1")}, []string{"1:standard"}},
		{"carried umbrella id keeps pack form (IsStrand does not strip it)", search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(9)}, []string{"2:pack"}},
		{"carried umbrella id still matches its own episode by name and date", search.Params{T: "tvsearch", TVDBID: i64(ch5), Season: I(2026), Ep: ep(t, "61")}, []string{"3:umbrella"}},
		{"rss serves carried-id releases under ch5 without stamping custody", search.Params{T: "tvsearch"}, []string{"4:umbrella", "3:daily", "3:umbrella", "2:pack", "1:standard"}},
	} {
		t.Run(r.name, func(t *testing.T) {
			res := do(t, s, r.p)
			if got := brief(res); !slices.Equal(got, r.want) {
				t.Fatalf("items %v, want %v", got, r.want)
			}
			for _, it := range res.Items {
				if it.Release.TorrentID == 4 {
					if it.Release.TVDBID == nil || *it.Release.TVDBID != custody {
						t.Fatalf("release 4 tvdb = %v, want %d", it.Release.TVDBID, custody)
					}
					continue
				}
				if it.Release.TVDBID == nil || *it.Release.TVDBID != ch5 {
					t.Fatalf("release %d tvdb = %v, want %d", it.Release.TorrentID, it.Release.TVDBID, ch5)
				}
			}
		})
	}
}
