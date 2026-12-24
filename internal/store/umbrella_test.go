package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
)

func TestDatedBetweenUsesAirDateElsePublishedUTC(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	day := func(v string) *model.Date { d, _ := model.ParseDate(v); return &d }
	airs := map[int64]*model.Date{1: day("2026-11-27"), 2: day("2026-11-30"), 3: day("2026-12-01"), 4: day("2026-11-26")}
	pubs := map[int64]time.Time{
		1: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), // air date in range, published far later: in
		2: time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC),
		3: time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC), // air date out of range, published in range: out
		4: time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC),
		5: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC),    // no air date: published, first second of the range
		6: time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC), // last second of the range
		7: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),     // first second after it
		8: time.Date(2026, 11, 26, 23, 59, 59, 0, time.UTC),
	}
	var rs []model.Release
	for id := int64(1); id <= 8; id++ {
		r := rel(id, "A S01E01")
		r.PublishedAt = pubs[id]
		rs = append(rs, r)
	}
	kf := func(r model.Release) model.Keys {
		k := keysFromTitle(r)
		k.AirDate = airs[r.TorrentID]
		return k
	}
	if _, err := s.UpsertFeedItems(ctx, rs, kf); err != nil {
		t.Fatal(err)
	}
	hits, err := s.DatedBetween(ctx, Filter{}, *day("2026-11-27"), *day("2026-11-30"))
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, h := range hits {
		got = append(got, h.Release.TorrentID)
	}
	slices.Sort(got)
	if want := []int64{1, 2, 5, 6}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestUmbrellaEpisodesReplaceWithCatalogueAtomically(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	d, _ := model.ParseDate("2026-11-28")
	series := []Series{{TVDBID: 5, Title: "Old", SeriesType: "standard", TitlesFold: []string{" old "}}}
	old := []UmbrellaEpisode{{TVDBID: 5, Season: 2026, Episode: 62, SceneSeason: 12, SceneEpisode: 3, AirDate: d, Title: "First"}, {TVDBID: 5, Season: 2026, Episode: 63, AirDate: d, Title: "Second"}}
	if _, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, series, old, t0, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.UmbrellaEpisodes(ctx)
	if err != nil || !slices.Equal(got, old) {
		t.Fatalf("stored %+v %v", got, err)
	}
	// A failure after the episode statements leaves the old episodes.
	if _, err := s.UpsertFeedItems(ctx, []model.Release{rel(1, "A S01E01")}, keysFromTitle); err != nil {
		t.Fatal(err)
	}
	if _, err := s.w.ExecContext(ctx, `CREATE TRIGGER fail_tvdb BEFORE UPDATE OF tvdb_id ON releases BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, series, old[:1], t0.Add(time.Hour), func(*int64, string, string) (int64, bool) { return 5, true }); err == nil {
		t.Fatal("expected failure")
	}
	if got, _ := s.UmbrellaEpisodes(ctx); !slices.Equal(got, old) {
		t.Fatalf("episodes changed: %+v", got)
	}
}
