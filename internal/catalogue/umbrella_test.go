package catalogue

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/store"
)

const (
	ch5Docs  = int64(123931)
	ch4Docs  = int64(81903)
	plainSer = int64(5001)
)

func uep(tvdb int64, season, episode int, air, title string) store.UmbrellaEpisode {
	d, err := model.ParseDate(air)
	if err != nil {
		panic(err)
	}
	return store.UmbrellaEpisode{TVDBID: tvdb, Season: season, Episode: episode, AirDate: d, Title: title}
}

// The golden cases for umbrella matching. The rules: the release's date is within one day before
// and two days after the air date; its significant name words (stop words and non-numeric words of
// under three letters dropped) number at least two; at least two thirds of them are words of the
// episode's full title; the best share wins and a tie gives no match.
func TestMatchUmbrella(t *testing.T) {
	ch5 := []store.UmbrellaEpisode{
		uep(ch5Docs, 2026, 61, "2026-11-27", "Inside the Night Ferry"),
		uep(ch5Docs, 2026, 62, "2026-11-28", "Raising the Royals: The Nannies Who Changed the Monarchy"),
		uep(ch5Docs, 2026, 63, "2026-11-29", "Tech Now and Then"),
		uep(ch5Docs, 2026, 64, "2026-11-29", "24 Hours in A&E: Night Shift"),
	}
	tie := []store.UmbrellaEpisode{
		uep(ch4Docs, 2026, 10, "2026-11-20", "The Last Lighthouse Keepers"),
		uep(ch4Docs, 2026, 11, "2026-11-20", "Lighthouse Keepers of the North"),
	}
	best := []store.UmbrellaEpisode{
		uep(ch4Docs, 2026, 12, "2026-11-20", "The Lighthouse Keepers"),
		uep(ch4Docs, 2026, 13, "2026-11-20", "Lighthouse Keepers of Cornwall at Christmas"),
	}
	tests := []struct {
		name    string
		release string
		date    string
		eps     []store.UmbrellaEpisode
		want    int // episode number, 0 for no match
	}{
		{"real example: 3 of 4 words in the full title, released on the air date", "The Nannies Who Shaped the Monarchy", "2026-11-28", ch5, 62},
		{"one day before the air date", "The Nannies Who Shaped the Monarchy", "2026-11-27", ch5, 62},
		{"two days after the air date", "The Nannies Who Shaped the Monarchy", "2026-11-30", ch5, 62},
		{"three days after is outside the window", "The Nannies Who Shaped the Monarchy", "2026-12-01", ch5, 0},
		{"two days before is outside the window", "The Nannies Who Shaped the Monarchy", "2026-11-26", ch5, 0},
		{"right title, air date 10 days off", "The Nannies Who Shaped the Monarchy", "2026-12-08", ch5, 0},
		{"same date, unrelated title", "Motorway Patrol Rush Hour", "2026-11-28", ch5, 0},
		{"under two thirds of the words", "The Nannies Who Ran Away With the Circus", "2026-11-28", ch5, 0},
		{"one significant word is below the two-word minimum", "Monarchy", "2026-11-28", ch5, 0},
		{"stop words do not count toward the minimum", "Of the Monarchy", "2026-11-28", ch5, 0},
		// Decision: a two-word generic name meets the two-word minimum, so "Tech Now" matches
		// "Tech Now and Then" when the dates agree. The minimum exists to stop one-word names
		// (above); a two-word name whose both words are in the title, aired within the window,
		// is accepted. A release that is itself a catalogue series is excluded elsewhere.
		{"two-word generic name meets the minimum", "Tech Now", "2026-11-29", ch5, 63},
		{"digits are significant even when short", "24 Hours in A and E", "2026-11-29", ch5, 64},
		{"two episodes with the same share: no match", "Lighthouse Keepers", "2026-11-20", tie, 0},
		{"the highest share wins", "Lighthouse Keepers of Cornwall", "2026-11-20", best, 13},
		{"no episodes", "The Nannies Who Shaped the Monarchy", "2026-11-28", nil, 0},
	}
	series := umbrellaSeries()
	for _, tt := range tests {
		m := NewUmbrellaMatcher(series, []int64{ch5Docs, ch4Docs}, tt.eps)
		got, ok := one(m.MatchUmbrella(hitOf(tt.release, tt.date, time.Time{}, nil)))
		switch {
		case tt.want == 0 && ok:
			t.Errorf("%s: matched E%d, want no match", tt.name, got.Episode)
		case tt.want != 0 && (!ok || got.Episode != tt.want):
			t.Errorf("%s: got E%d, %v; want E%d", tt.name, got.Episode, ok, tt.want)
		}
	}
}

func umbrellaSeries() []store.Series {
	return toStoreSeries([]sonarrSeries{
		{ID: 7, TVDBID: ch5Docs, Title: "Channel 5 (UK) Documentaries", SeriesType: "standard", AlternateTitles: []struct {
			Title string `json:"title"`
		}{{Title: "CH5"}}},
		{ID: 8, TVDBID: ch4Docs, Title: "Channel 4 (UK) Documentaries", SeriesType: "standard"},
		{ID: 9, TVDBID: plainSer, Title: "Harbour Lights", SeriesType: "standard"},
	})
}

func hitOf(name, air string, published time.Time, tvdb *int64) store.Hit {
	k := model.Keys{NameFold: " " + normalise.Fold(name) + " ", Forms: model.FormDaily}
	if air != "" {
		d, _ := model.ParseDate(air)
		k.AirDate = &d
	}
	return store.Hit{Release: model.Release{TorrentID: 1, RawTitle: name, PublishedAt: published, TVDBID: tvdb}, Keys: k}
}

// one is the single episode of a match.
func one(eps []store.UmbrellaEpisode) (store.UmbrellaEpisode, bool) {
	if len(eps) != 1 {
		return store.UmbrellaEpisode{}, false
	}
	return eps[0], true
}

func TestMatcherUmbrella(t *testing.T) {
	eps := []store.UmbrellaEpisode{
		uep(ch5Docs, 2026, 62, "2026-11-28", "Raising the Royals: The Nannies Who Changed the Monarchy"),
		uep(ch5Docs, 2026, 3, "2026-01-05", "Harbour Lights at Night"),
		uep(ch5Docs, 2025, 90, "2025-12-30", "Winter on the Moors"),
		uep(ch4Docs, 2026, 5, "2026-11-28", "Nannies Who Changed the Monarchy Abroad"),
	}
	// ch4Docs is not configured as an umbrella series, so its episode is ignored and is no rival.
	m := NewUmbrellaMatcher(umbrellaSeries(), []int64{ch5Docs, 424242}, eps)
	if name, ok := m.UmbrellaName(ch5Docs); !ok || name != "Channel 5 (UK) Documentaries" {
		t.Errorf("UmbrellaName(ch5) = %q, %v", name, ok)
	}
	for _, id := range []int64{ch4Docs, plainSer, 424242} {
		if _, ok := m.UmbrellaName(id); ok {
			t.Errorf("UmbrellaName(%d) is an umbrella series", id)
		}
	}
	for _, q := range []string{"CH5", "ch5", "Channel 5 UK Documentaries", "Channel 5 (UK) Documentaries"} {
		if id, ok := m.UmbrellaByTitle(q); !ok || id != ch5Docs {
			t.Errorf("UmbrellaByTitle(%q) = %d, %v", q, id, ok)
		}
	}
	for _, q := range []string{"Channel 4 UK Documentaries", "Harbour Lights", "Channel 5", ""} {
		if id, ok := m.UmbrellaByTitle(q); ok {
			t.Errorf("UmbrellaByTitle(%q) = %d", q, id)
		}
	}
	if got := m.UmbrellaEpisodes(ch5Docs, 2026); len(got) != 2 || got[0].Episode != 3 || got[1].Episode != 62 {
		t.Errorf("UmbrellaEpisodes(ch5, 2026) = %+v", got)
	}
	if got := m.UmbrellaEpisodes(ch4Docs, 2026); got != nil {
		t.Errorf("UmbrellaEpisodes of a series that is not configured = %+v", got)
	}
	if from, to, ok := m.UmbrellaSpan(); !ok || from.String() != "2025-12-30" || to.String() != "2026-11-28" {
		t.Errorf("UmbrellaSpan = %v %v %v", from, to, ok)
	}

	pub := time.Date(2026, 11, 28, 21, 0, 0, 0, time.UTC)
	other := plainSer
	own := ch5Docs
	tests := []struct {
		name string
		hit  store.Hit
		want int
	}{
		{"parsed air date", hitOf("The Nannies Who Shaped the Monarchy", "2026-11-28", pub.Add(72*time.Hour), nil), 62},
		{"no air date: the published date in UTC", hitOf("The Nannies Who Shaped the Monarchy", "", pub, nil), 62},
		{"published late in another zone still uses the UTC date", hitOf("The Nannies Who Shaped the Monarchy", "", time.Date(2026, 12, 1, 0, 30, 0, 0, time.FixedZone("x", 2*3600)), nil), 62},
		{"a release already given the umbrella id still matches", hitOf("The Nannies Who Shaped the Monarchy", "2026-11-28", pub, &own), 62},
		{"a release with another series' id never matches", hitOf("The Nannies Who Shaped the Monarchy", "2026-11-28", pub, &other), 0},
		{"an exact catalogue match for another series never matches", hitOf("Harbour Lights", "2026-01-05", pub, nil), 0},
	}
	for _, tt := range tests {
		got, ok := one(m.MatchUmbrella(tt.hit))
		switch {
		case tt.want == 0 && ok:
			t.Errorf("%s: matched %+v", tt.name, got)
		case tt.want != 0 && (!ok || got.Episode != tt.want || got.TVDBID != ch5Docs || got.Season != 2026):
			t.Errorf("%s: got %+v, %v; want E%d", tt.name, got, ok, tt.want)
		}
	}
	var nilM *Matcher
	if len(nilM.MatchUmbrella(tests[0].hit)) > 0 || nilM.IsStrand(tests[0].hit) {
		t.Error("nil matcher matched")
	}
}

type fakeSonarr struct {
	series      []byte
	episodes    map[string][]byte // by seriesId
	failEps     atomic.Bool
	epRequests  atomic.Int32
	badRequests atomic.Int32
}

func (f *fakeSonarr) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != testKey {
			f.badRequests.Add(1)
			http.Error(w, "unauthorised", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v3/series":
			_, _ = w.Write(f.series)
		case "/api/v3/episode":
			f.epRequests.Add(1)
			if f.failEps.Load() {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			b, ok := f.episodes[r.URL.Query().Get("seriesId")]
			if !ok {
				f.badRequests.Add(1)
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(b)
		default:
			f.badRequests.Add(1)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRefreshLoadsUmbrellaEpisodes(t *testing.T) {
	ctx := context.Background()
	f := &fakeSonarr{
		series: mustJSON(t, []map[string]any{
			{"id": 7, "tvdbId": ch5Docs, "title": "Channel 5 (UK) Documentaries", "seriesType": "standard", "alternateTitles": []map[string]any{{"title": "CH5"}}},
			{"id": 9, "tvdbId": plainSer, "title": "Harbour Lights", "seriesType": "standard"},
		}),
		episodes: map[string][]byte{"7": mustJSON(t, []map[string]any{
			{"seriesId": 7, "seasonNumber": 2026, "episodeNumber": 62, "title": "Raising the Royals: The Nannies Who Changed the Monarchy", "airDate": "2026-11-28", "airDateUtc": "2026-11-28T21:00:00Z", "sceneSeasonNumber": 12, "sceneEpisodeNumber": 3},
			{"seriesId": 7, "seasonNumber": 2026, "episodeNumber": 65, "title": "No Scene Numbers", "airDate": "2026-10-01"},
			{"seriesId": 7, "seasonNumber": 2026, "episodeNumber": 63, "title": "Not Yet Scheduled"},
			{"seriesId": 7, "seasonNumber": 2026, "episodeNumber": 64, "title": "Blank Date", "airDate": ""},
		})},
	}
	srv := f.start(t)
	st := openStore(t)
	// 81903 is configured but not in Sonarr: no request is made for it.
	c := New(st, srv.URL, testKey).WithUmbrella([]int64{ch5Docs, ch4Docs})
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.epRequests.Load(); n != 1 {
		t.Errorf("%d episode requests, want 1 (only the umbrella series in Sonarr)", n)
	}
	if n := f.badRequests.Load(); n != 0 {
		t.Errorf("%d unexpected requests", n)
	}
	stored, err := st.UmbrellaEpisodes(ctx)
	scened := uep(ch5Docs, 2026, 62, "2026-11-28", "Raising the Royals: The Nannies Who Changed the Monarchy")
	scened.SceneSeason, scened.SceneEpisode = 12, 3
	if err != nil || len(stored) != 2 || stored[0] != scened || stored[1] != uep(ch5Docs, 2026, 65, "2026-10-01", "No Scene Numbers") {
		t.Fatalf("stored umbrella episodes %+v %v (episodes with no air date are skipped)", stored, err)
	}
	hit := hitOf("The Nannies Who Shaped the Monarchy", "2026-11-28", time.Time{}, nil)
	if e, ok := one(c.Matcher().MatchUmbrella(hit)); !ok || e.Episode != 62 {
		t.Fatalf("refreshed matcher: %+v %v", e, ok)
	}
	if id, ok := c.Matcher().UmbrellaByTitle("CH5"); !ok || id != ch5Docs {
		t.Fatalf("alias: %d %v", id, ok)
	}

	// A failed episode fetch fails the refresh and keeps the old set, in the store and in memory.
	f.failEps.Store(true)
	if err := c.Refresh(ctx); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("refresh with failing episodes: %v", err)
	}
	if e, ok := one(c.Matcher().MatchUmbrella(hit)); !ok || e.Episode != 62 {
		t.Fatalf("matcher lost the old set: %+v %v", e, ok)
	}
	if stored, _ := st.UmbrellaEpisodes(ctx); len(stored) != 2 {
		t.Fatalf("store lost the old set: %+v", stored)
	}

	// A restart loads the stored episodes before any refresh.
	c2 := New(st, srv.URL, testKey).WithUmbrella([]int64{ch5Docs})
	if err := c2.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if e, ok := one(c2.Matcher().MatchUmbrella(hit)); !ok || e.Episode != 62 {
		t.Fatalf("loaded matcher: %+v %v", e, ok)
	}
	// Without the id configured the stored episodes are not used.
	c3 := New(st, srv.URL, testKey)
	if err := c3.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if len(c3.Matcher().MatchUmbrella(hit)) > 0 {
		t.Fatal("umbrella match with no umbrella series configured")
	}
}

// A release that already carries one umbrella series' TVDB id (from an import) is matched only
// against that series' episodes, so a better title match in another umbrella series never
// overrides the imported id or ties it away.
func TestMatchUmbrellaKeepsTheCarriedUmbrellaID(t *testing.T) {
	eps := []store.UmbrellaEpisode{
		uep(ch5Docs, 2026, 62, "2026-11-28", "Raising the Royals: The Nannies Who Changed the Monarchy"),
		uep(ch4Docs, 2026, 5, "2026-11-28", "The Nannies Who Shaped the Monarchy"),
	}
	m := NewUmbrellaMatcher(umbrellaSeries(), []int64{ch5Docs, ch4Docs}, eps)
	pub := time.Date(2026, 11, 28, 21, 0, 0, 0, time.UTC)
	five, four := ch5Docs, ch4Docs
	for _, tt := range []struct {
		name    string
		carried *int64
		wantID  int64
		wantEp  int
	}{
		{"no id: the better title wins", nil, ch4Docs, 5},
		{"carries channel 5: only channel 5 episodes", &five, ch5Docs, 62},
		{"carries channel 4: only channel 4 episodes", &four, ch4Docs, 5},
	} {
		got, ok := one(m.MatchUmbrella(hitOf("The Nannies Who Shaped the Monarchy", "2026-11-28", pub, tt.carried)))
		if !ok || got.TVDBID != tt.wantID || got.Episode != tt.wantEp {
			t.Errorf("%s: got %+v, %v; want %d E%d", tt.name, got, ok, tt.wantID, tt.wantEp)
		}
	}
}

func TestMatchUmbrellaCarriedIDOverridesExactTitle(t *testing.T) {
	own := uep(ch5Docs, 2026, 3, "2026-01-05", "Harbour Lights at Night")
	other := uep(ch4Docs, 2026, 8, "2026-01-05", "Harbour Lights")
	m := NewUmbrellaMatcher(umbrellaSeries(), []int64{ch5Docs, ch4Docs}, []store.UmbrellaEpisode{own, other})
	h := hitOf("Harbour Lights", "2026-01-05", time.Time{}, nil)
	if got := m.MatchUmbrella(h); len(got) != 0 {
		t.Errorf("without carried id: matched %+v, want no match for an exact non-umbrella title", got)
	}
	id := ch5Docs
	h.Release.TVDBID = &id
	if got := m.MatchUmbrella(h); len(got) != 1 || got[0] != own {
		t.Errorf("with carried id: matched %+v, want only episode 3 of the carried umbrella series", got)
	}
}

// Releases named after their strand are matched by air date and the rest of the name, whatever
// numbers they carry.
func TestMatchStrand(t *testing.T) {
	const report, custody, spinOff = int64(6001), int64(6002), int64(6003)
	m := NewUmbrellaMatcher(toStoreSeries([]sonarrSeries{
		{ID: 1, TVDBID: report, Title: "Harbour Report"},
		{ID: 2, TVDBID: custody, Title: "Night Custody"},
		{ID: 3, TVDBID: spinOff, Title: "Night Custody Abroad"},
	}), []int64{report, custody}, []store.UmbrellaEpisode{
		uep(report, 2026, 6, "2026-02-16", "Framed for Arson?"),
		uep(report, 2026, 8, "2026-09-24", "The Quarry Files Exposed"),
		uep(custody, 0, 16, "2026-03-21", "The Canal Case (2)"),
		uep(custody, 0, 15, "2026-03-20", "The Canal Case (1)"),
		uep(custody, 0, 18, "2023-12-10", "The Prowler"),
		uep(custody, 0, 23, "2024-09-09", "Remedy (1)"),
		uep(custody, 0, 24, "2024-09-10", "Remedy (2)"),
		uep(custody, 0, 30, "2025-05-01", "Morning (1)"),
		uep(custody, 0, 31, "2025-05-01", "Morning (2)"),
	})
	mk := func(name, epTitle, air, raw string, pack bool) store.Hit {
		h := hitOf(name, air, time.Date(2026, 2, 16, 22, 0, 0, 0, time.UTC), nil)
		h.Keys.EpisodeTitleFold, h.Keys.IsPack = " "+normalise.Fold(epTitle)+" ", pack
		if raw != "" {
			h.Release.RawTitle = raw
		}
		return h
	}
	for _, tt := range []struct {
		name         string
		hit          store.Hit
		season, want int // episode, 0 for none
	}{
		{"title after a dash", mk("Harbour Report", "Framed for Arson", "2026-02-16", "", false), 2026, 6},
		{"title after a colon, so in the name", mk("Harbour Report: Framed for Arson?", "", "2026-02-16", "", false), 2026, 6},
		{"dated a day late, title agrees", mk("Harbour Report", "Quarry Files Exposed", "2026-09-25", "", false), 2026, 8},
		{"dated a day late, no title", mk("Harbour Report", "", "2026-09-25", "", false), 0, 0},
		{"right date, another title", mk("Harbour Report", "Something Else Entirely", "2026-02-16", "", false), 0, 0},
		{"no air date: published date and title", mk("Harbour Report: Framed for Arson", "", "", "", false), 2026, 6},
		{"no air date and no title", mk("Harbour Report", "", "", "", false), 0, 0},
		{"broadcaster's numbers, so only the date", mk("Night Custody", "", "2023-12-10", "Night Custody S11E01 (10 Dec 2023)", false), 0, 18},
		{"part number in the raw title", mk("Night Custody The Canal Case", "", "2026-03-20", "Night Custody The Canal Case Part 1 (20 March 2026)", false), 0, 15},
		{"part 2 dated a day early", mk("Night Custody The Canal Case", "", "2026-03-20", "Night Custody The Canal Case Part 2 (20 March 2026)", false), 0, 16},
		{"1of2 and nothing else", mk("Night Custody Pt 1of2", "", "2024-09-09", "Night Custody Pt 1of2 (09 Sept 2024)", false), 0, 23},
		{"pt1 joined on", mk("Night Custody: Remedy Pt2", "", "2024-09-10", "Night Custody: Remedy Pt2 (10 Sept 2024)", false), 0, 24},
		{"two parts on one day", mk("Night Custody", "Morning Pt 2", "2025-05-01", "Night Custody - Morning Pt 2 (01 May 2025)", false), 0, 31},
		{"two parts on one day and no part number: tie", mk("Night Custody", "Morning", "2025-05-01", "", false), 0, 0},
		{"a pack", mk("Night Custody", "", "2023-12-10", "", true), 0, 0},
		{"a longer catalogue title is another series", mk("Night Custody Abroad Special", "", "2023-12-10", "", false), 0, 0},
	} {
		got, ok := one(m.MatchUmbrella(tt.hit))
		if ok != (tt.want != 0) || ok && (got.Season != tt.season || got.Episode != tt.want) {
			t.Errorf("%s: %+v %v, want S%dE%d", tt.name, got, ok, tt.season, tt.want)
		}
	}
	if !m.IsStrand(mk("Night Custody", "", "", "", true)) || m.IsStrand(mk("Night Custody Abroad", "", "", "", false)) || m.IsStrand(mk("Other Show", "", "", "", false)) {
		t.Error("IsStrand is wrong")
	}
}

func TestMatchUmbrellaByNameEdges(t *testing.T) {
	m := NewUmbrellaMatcher(umbrellaSeries(), []int64{ch5Docs}, []store.UmbrellaEpisode{
		uep(ch5Docs, 2026, 70, "2026-11-28", "Lighthouse: The World's Loneliest Job"),
	})
	base := hitOf("Lighthouse", "2026-11-28", time.Time{}, nil)
	base.Keys.EpisodeTitleFold = " " + normalise.Fold("The World's Loneliest Job") + " "
	if e, ok := one(m.MatchUmbrella(base)); !ok || e.Episode != 70 {
		t.Errorf("subtitle after a dash: %+v %v", e, ok)
	}
	pack := base
	pack.Keys.IsPack = true
	old, year := hitOf("Lighthouse Loneliest Job", "", time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC), nil), 1975
	if _, ok := one(m.MatchUmbrella(old)); !ok {
		t.Error("published on the air date: no match")
	}
	old.Keys.Year = &year
	if len(m.MatchUmbrella(pack)) > 0 || len(m.MatchUmbrella(old)) > 0 {
		t.Error("a pack or another year's programme matched")
	}
}

// Two strands can list one programme; it is served as both.
func TestMatchUmbrellaInTwoStrands(t *testing.T) {
	m := NewUmbrellaMatcher(umbrellaSeries(), []int64{ch5Docs, ch4Docs}, []store.UmbrellaEpisode{
		uep(ch5Docs, 2026, 70, "2026-11-28", "The Lighthouse Keepers"),
		uep(ch4Docs, 2026, 8, "2026-11-28", "The Lighthouse Keepers"),
	})
	got := m.MatchUmbrella(hitOf("The Lighthouse Keepers", "2026-11-28", time.Time{}, nil))
	if len(got) != 2 || got[0].TVDBID != ch4Docs || got[1].TVDBID != ch5Docs {
		t.Fatalf("%+v", got)
	}
}

func TestMatchStrandHonoursCarriedUmbrellaID(t *testing.T) {
	const custody = int64(6002)
	series := toStoreSeries([]sonarrSeries{
		{ID: 7, TVDBID: ch5Docs, Title: "Channel 5 (UK) Documentaries"},
		{ID: 2, TVDBID: custody, Title: "Night Custody"},
	})
	eps := []store.UmbrellaEpisode{
		uep(custody, 0, 15, "2026-03-20", "The Canal Case"),
		uep(ch5Docs, 2026, 60, "2026-03-20", "Coastal Rescue"),
		uep(ch5Docs, 2026, 61, "2026-04-01", "Night Custody Behind Bars"),
	}
	m := NewUmbrellaMatcher(series, []int64{ch5Docs, custody}, eps)

	pub := time.Date(2026, 3, 20, 22, 0, 0, 0, time.UTC)
	mk := func(name, epTitle, air, raw string, tvdb int64) store.Hit {
		h := hitOf(name, air, pub, &tvdb)
		h.Keys.EpisodeTitleFold = " " + normalise.Fold(epTitle) + " "
		if raw != "" {
			h.Release.RawTitle = raw
		}
		return h
	}

	// Carried ch5Docs must not be matched or treated as a strand of custody even when its title starts with "Night Custody".
	mismatch := mk("Night Custody", "The Canal Case", "2026-03-20", "Night Custody - The Canal Case S11E01 (20 Mar 2026)", ch5Docs)
	if m.IsStrand(mismatch) {
		t.Error("IsStrand returned true for a release carrying a different umbrella id")
	}
	if got := m.MatchUmbrella(mismatch); len(got) > 0 {
		t.Errorf("MatchUmbrella matched %+v for mismatched carried umbrella id, want none", got)
	}

	// Carried ch5Docs can still match ch5Docs by name and date when ch5Docs actually has that episode.
	ownEpisode := mk("Night Custody Behind Bars", "", "2026-04-01", "Night Custody Behind Bars (01 Apr 2026)", ch5Docs)
	if m.IsStrand(ownEpisode) {
		t.Error("IsStrand returned true for a release carrying ch5Docs whose title starts with Night Custody")
	}
	if got, ok := one(m.MatchUmbrella(ownEpisode)); !ok || got.TVDBID != ch5Docs || got.Episode != 61 {
		t.Errorf("MatchUmbrella(ownEpisode) = %+v, %v; want ch5Docs E61", got, ok)
	}

	// Carrying custody's own id still behaves as a Night Custody strand.
	sameStrand := mk("Night Custody", "The Canal Case", "2026-03-20", "Night Custody - The Canal Case S11E01 (20 Mar 2026)", custody)
	if !m.IsStrand(sameStrand) {
		t.Error("IsStrand returned false for a release carrying the strand's own umbrella id")
	}
	if got, ok := one(m.MatchUmbrella(sameStrand)); !ok || got.TVDBID != custody || got.Episode != 15 {
		t.Errorf("MatchUmbrella(sameStrand) = %+v, %v; want custody E15", got, ok)
	}
}

func TestUmbrellaWithYearAndExplicitAlternate(t *testing.T) {
	ctx := context.Background()
	const doc5, doc4 = int64(7001), int64(7002)
	f := &fakeSonarr{
		series: mustJSON(t, []map[string]any{
			{
				"id": 1, "tvdbId": doc5, "title": "Channel 5 Documentaries (2020)", "seriesType": "standard",
				"alternateTitles": []map[string]any{{"title": "Channel 5 Documentaries"}},
			},
			{
				"id": 2, "tvdbId": doc4, "title": "Channel 4 Documentaries (2021)", "seriesType": "standard",
			},
		}),
		episodes: map[string][]byte{
			"1": mustJSON(t, []map[string]any{
				{"seriesId": 1, "seasonNumber": 2026, "episodeNumber": 12, "title": "The Canal Case", "airDate": "2026-11-28"},
			}),
			"2": mustJSON(t, []map[string]any{
				{"seriesId": 2, "seasonNumber": 2026, "episodeNumber": 3, "title": "Harbour Watch", "airDate": "2026-11-28"},
			}),
		},
	}
	srv := f.start(t)
	st := openStore(t)

	c := New(st, srv.URL, testKey).WithUmbrella([]int64{doc5, doc4})
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	c2 := New(st, srv.URL, testKey).WithUmbrella([]int64{doc5, doc4})
	if err := c2.Load(ctx); err != nil {
		t.Fatal(err)
	}

	hit := hitOf("Channel 5 Documentaries", "2026-11-28", time.Time{}, nil)
	hit.Keys.EpisodeTitleFold = " " + normalise.Fold("The Canal Case") + " "
	guessHit := hitOf("Channel 4 Documentaries", "2026-11-28", time.Time{}, nil)
	guessHit.Keys.EpisodeTitleFold = " " + normalise.Fold("Harbour Watch") + " "

	for name, m := range map[string]*Matcher{"refresh": c.Matcher(), "reload": c2.Matcher()} {
		if id, ok := m.UmbrellaByTitle("Channel 5 Documentaries"); !ok || id != doc5 {
			t.Errorf("%s: UmbrellaByTitle(explicit yearless alternate) = %d, %v; want %d, true", name, id, ok, doc5)
		}
		if id, ok := m.UmbrellaByTitle("Channel 4 Documentaries"); ok {
			t.Errorf("%s: UmbrellaByTitle(year-stripped guess) = %d, want false", name, id)
		}
		if !m.IsStrand(hit) {
			t.Errorf("%s: IsStrand returned false for explicit yearless alternate of umbrella series", name)
		}
		if e, ok := one(m.MatchUmbrella(hit)); !ok || e.TVDBID != doc5 || e.Episode != 12 {
			t.Errorf("%s: MatchUmbrella = %+v, %v; want %d E12", name, e, ok, doc5)
		}
		if m.IsStrand(guessHit) {
			t.Errorf("%s: IsStrand returned true for year-stripped guess of umbrella series", name)
		}
		if got := m.MatchUmbrella(guessHit); len(got) > 0 {
			t.Errorf("%s: MatchUmbrella matched %+v for year-stripped guess, want none", name, got)
		}
	}
}
