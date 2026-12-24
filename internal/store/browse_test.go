package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
	"github.com/rknightion/rss2torznab/internal/store"
)

func seedBrowse(t *testing.T) *store.Store {
	t.Helper()
	s := searchtest.Open(t)
	std := model.FormStandard
	searchtest.Seed(t, s,
		searchtest.Spec{ID: 1, Name: "alpha", Forms: std, TVDB: 70},
		searchtest.Spec{ID: 2, Name: "beta 100%", Forms: 0},
		searchtest.Spec{ID: 3, Name: "gamma", Forms: std, Type: "Radio"},
		searchtest.Spec{ID: 4, Name: "delta", Forms: std, CatID: searchtest.I(9)},
		searchtest.Spec{ID: 5, Name: "epsilon", Forms: std, Gone: true, TVDB: 70},
		searchtest.Spec{ID: 6, Name: "zeta", Forms: std, Imported: true},
	)
	return s
}

var browseServing = store.Filter{Types: []string{"HD1080p"}, ExcludeCategoryIDs: []int{9}}

func TestBrowseStatesPartitionTheStore(t *testing.T) {
	s := seedBrowse(t)
	id := int64(70)
	for name, tc := range map[string]struct {
		q    store.BrowseQuery
		want []int64
	}{
		"all, newest first":      {store.BrowseQuery{}, []int64{6, 5, 4, 3, 2, 1}},
		"served":                 {store.BrowseQuery{State: store.BrowseServed}, []int64{6, 2, 1}},
		"not recognised":         {store.BrowseQuery{State: store.BrowseRaw}, []int64{2}},
		"not served":             {store.BrowseQuery{State: store.BrowseHidden}, []int64{4, 3}},
		"gone":                   {store.BrowseQuery{State: store.BrowseGone}, []int64{5}},
		"by source":              {store.BrowseQuery{Source: "import"}, []int64{6}},
		"by type":                {store.BrowseQuery{Type: "Radio"}, []int64{3}},
		"by series":              {store.BrowseQuery{TVDBID: &id}, []int64{5, 1}},
		"part of a word":         {store.BrowseQuery{Words: []store.BrowseWord{{Text: "LPH", Fold: "lph"}}}, []int64{1}},
		"percent is not a glob":  {store.BrowseQuery{Words: []store.BrowseWord{{Text: "100%"}}}, []int64{2}},
		"percent spans nothing":  {store.BrowseQuery{Words: []store.BrowseWord{{Text: "ta%10"}}}, nil},
		"underscore is no glob":  {store.BrowseQuery{Words: []store.BrowseWord{{Text: "a_pha"}}}, nil},
		"every word must appear": {store.BrowseQuery{Words: []store.BrowseWord{{Text: "alpha", Fold: "alpha"}, {Text: "beta", Fold: "beta"}}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			tc.q.Serving, tc.q.Limit = browseServing, 50
			hits, total, err := s.Browse(context.Background(), tc.q)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, h := range hits {
				got = append(got, h.Release.TorrentID)
			}
			if !slices.Equal(got, tc.want) || total != len(tc.want) {
				t.Fatalf("got %v (total %d), want %v", got, total, tc.want)
			}
		})
	}
}

func TestBrowsePagesKeepTheTotal(t *testing.T) {
	s := seedBrowse(t)
	hits, total, err := s.Browse(context.Background(), store.BrowseQuery{Serving: browseServing, Limit: 2, Offset: 4})
	if err != nil || total != 6 || len(hits) != 2 || hits[0].Release.TorrentID != 2 {
		t.Fatalf("got %d hits of %d, err %v", len(hits), total, err)
	}
}

func TestTotals(t *testing.T) {
	s := seedBrowse(t)
	got, err := s.Totals(context.Background(), browseServing, searchtest.Base)
	want := store.Totals{Releases: 6, Served: 3, Raw: 1, Hidden: 2, Gone: 1, New: 6, Matched: 2}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
	if got, _ := s.Totals(context.Background(), browseServing, searchtest.Base.Add(time.Second)); got.New != 0 {
		t.Fatalf("new since later: %d, want 0", got.New)
	}
	by, err := s.ReleasesBySeries(context.Background())
	if err != nil || by[70].Releases != 1 {
		t.Fatalf("series 70: %+v, %v; want 1 release, the gone one left out", by[70], err)
	}
	empty := searchtest.Open(t)
	if got, err := empty.Totals(context.Background(), browseServing, searchtest.Base); err != nil || got != (store.Totals{}) {
		t.Fatalf("empty store: %+v, %v", got, err)
	}
	if n, err := s.CountUnplaced(context.Background()); err != nil || n != 1 {
		t.Fatalf("CountUnplaced: %d, %v; want 1", n, err)
	}
	if n, err := empty.CountUnplaced(context.Background()); err != nil || n != 0 {
		t.Fatalf("empty CountUnplaced: %d, %v; want 0", n, err)
	}
}
