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

func day(t *testing.T, s string) model.Date {
	t.Helper()
	d, err := model.ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The golden cases for umbrella matching. The rules: the release's date is within one day before
// and two days after the air date; its significant name words (stop words and non-numeric words of
// under three letters dropped) number at least two; at least two thirds of them are words of the
// episode's full title; the best share wins and a tie gives no match.
func TestMatchEpisode(t *testing.T) {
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
	for _, tt := range tests {
		got, ok := MatchEpisode(normalise.Fold(tt.release), day(t, tt.date), tt.eps)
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
		got, ok := m.MatchUmbrella(tt.hit)
		switch {
		case tt.want == 0 && ok:
			t.Errorf("%s: matched %+v", tt.name, got)
		case tt.want != 0 && (!ok || got.Episode != tt.want || got.TVDBID != ch5Docs || got.Season != 2026):
			t.Errorf("%s: got %+v, %v; want E%d", tt.name, got, ok, tt.want)
		}
	}
	var nilM *Matcher
	if _, ok := nilM.MatchUmbrella(tests[0].hit); ok {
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
			{"seriesId": 7, "seasonNumber": 2026, "episodeNumber": 62, "title": "Raising the Royals: The Nannies Who Changed the Monarchy", "airDate": "2026-11-28", "airDateUtc": "2026-11-28T21:00:00Z"},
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
	if err != nil || len(stored) != 1 || stored[0] != uep(ch5Docs, 2026, 62, "2026-11-28", "Raising the Royals: The Nannies Who Changed the Monarchy") {
		t.Fatalf("stored umbrella episodes %+v %v (episodes with no air date are skipped)", stored, err)
	}
	hit := hitOf("The Nannies Who Shaped the Monarchy", "2026-11-28", time.Time{}, nil)
	if e, ok := c.Matcher().MatchUmbrella(hit); !ok || e.Episode != 62 {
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
	if e, ok := c.Matcher().MatchUmbrella(hit); !ok || e.Episode != 62 {
		t.Fatalf("matcher lost the old set: %+v %v", e, ok)
	}
	if stored, _ := st.UmbrellaEpisodes(ctx); len(stored) != 1 {
		t.Fatalf("store lost the old set: %+v", stored)
	}

	// A restart loads the stored episodes before any refresh.
	c2 := New(st, srv.URL, testKey).WithUmbrella([]int64{ch5Docs})
	if err := c2.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if e, ok := c2.Matcher().MatchUmbrella(hit); !ok || e.Episode != 62 {
		t.Fatalf("loaded matcher: %+v %v", e, ok)
	}
	// Without the id configured the stored episodes are not used.
	c3 := New(st, srv.URL, testKey)
	if err := c3.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := c3.Matcher().MatchUmbrella(hit); ok {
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
		got, ok := m.MatchUmbrella(hitOf("The Nannies Who Shaped the Monarchy", "2026-11-28", pub, tt.carried))
		if !ok || got.TVDBID != tt.wantID || got.Episode != tt.wantEp {
			t.Errorf("%s: got %+v, %v; want %d E%d", tt.name, got, ok, tt.wantID, tt.wantEp)
		}
	}
}
