package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/ratelimit"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rss2torznab.db")
	s, err := Open(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, p
}

var t0 = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

func rel(id int64, title string) model.Release {
	return model.Release{TorrentID: id, RawTitle: title, Type: "HD1080p", SizeBytes: 1 << 30, PublishedAt: t0.Add(time.Duration(id) * time.Minute),
		Source: "feed:latest", FirstSeenAt: t0, LastSeenAt: t0, SeenCount: 1}
}

// keysFromTitle is a stand-in normaliser: the folded name is the title's words before " S".
func keysFromTitle(r model.Release) model.Keys {
	name := strings.ToLower(strings.SplitN(r.RawTitle, " S", 2)[0])
	return model.Keys{NameFold: " " + name + " ", Forms: model.FormStandard, Version: 1, ProfileHash: "h1"}
}

func TestFeedUpsertStoresOnceAndCountsSeen(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	if st, err := s.UpsertFeedItems(ctx, []model.Release{rel(1, "Show S01E01")}, keysFromTitle); err != nil || st.New != 1 {
		t.Fatalf("first upsert: %+v %v", st, err)
	}
	if st, err := s.UpsertFeedItems(ctx, []model.Release{rel(1, "Show S01E01")}, keysFromTitle); err != nil || st.Seen != 1 {
		t.Fatalf("second upsert: %+v %v", st, err)
	}
	h, err := s.Get(ctx, 1)
	if err != nil || h.Release.SeenCount != 2 {
		t.Fatalf("seen count %d, %v", h.Release.SeenCount, err)
	}
	if n, _ := s.Count(ctx); n != 1 {
		t.Fatalf("count %d", n)
	}
}

func TestRenamedTitleUpdatesKeys(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	_, _ = s.UpsertFeedItems(ctx, []model.Release{rel(1, "Old Name S01E01")}, keysFromTitle)
	st, err := s.UpsertFeedItems(ctx, []model.Release{rel(1, "New Name S01E01")}, keysFromTitle)
	if err != nil || st.Renamed != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	h, _ := s.Get(ctx, 1)
	if h.Release.RawTitle != "New Name S01E01" || h.Keys.NameFold != " new name " {
		t.Fatalf("got %q / %q", h.Release.RawTitle, h.Keys.NameFold)
	}
}

func TestImportNeverOverwritesFeedButFillsNulls(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	_, _ = s.UpsertFeedItems(ctx, []model.Release{rel(1, "Show S01E01")}, keysFromTitle)
	imp := rel(1, "Different Title S09E09")
	tvdb := int64(777)
	imp.TVDBID = &tvdb
	st, err := s.UpsertImported(ctx, []model.Release{imp}, keysFromTitle)
	if err != nil || st.Filled != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	h, _ := s.Get(ctx, 1)
	if h.Release.RawTitle != "Show S01E01" || h.Release.Source != "feed:latest" {
		t.Fatalf("feed row overwritten: %+v", h.Release)
	}
	if h.Release.TVDBID == nil || *h.Release.TVDBID != 777 || h.Release.TVDBSource != model.TVDBSourceImport {
		t.Fatalf("tvdb not filled: %v %q", h.Release.TVDBID, h.Release.TVDBSource)
	}
	if st, _ := s.UpsertImported(ctx, []model.Release{imp}, keysFromTitle); st.Duplicate != 1 {
		t.Fatalf("second import: %+v", st)
	}
}

func TestUpsertImportedWithRunCommitsBothOrNeither(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	build := func(st UpsertStats) ImportRun {
		return ImportRun{SHA256: "abc", Path: "p", LastLine: 2, New: st.New, StartedAt: t0}
	}
	st, err := s.UpsertImportedWithRun(ctx, []model.Release{rel(1, "Show S01E01"), rel(2, "Show S01E02")}, keysFromTitle, build)
	if err != nil || st.New != 2 {
		t.Fatalf("%+v %v", st, err)
	}
	if n, _ := s.Count(ctx); n != 2 {
		t.Fatalf("count %d, want 2", n)
	}
	if run, _ := s.ImportRun(ctx, "abc"); run.LastLine != 2 || run.New != 2 {
		t.Fatalf("checkpoint %+v", run)
	}

	// Break the checkpoint write: the releases must roll back with it.
	if _, err := s.w.ExecContext(ctx, `DROP TABLE import_runs`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertImportedWithRun(ctx, []model.Release{rel(3, "Show S01E03")}, keysFromTitle, build); err == nil {
		t.Fatal("want an error from the checkpoint write")
	}
	if n, _ := s.Count(ctx); n != 2 {
		t.Fatalf("count %d after a failed checkpoint, want 2", n)
	}
}

func TestFeedOverImportedRowTakesOverAndKeepsSnapshot(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	imp := rel(5, "Show S01E05")
	imp.Snapshot = &model.Snapshot{Seeders: 7, ObservedAt: t0}
	_, _ = s.UpsertImported(ctx, []model.Release{imp}, keysFromTitle)
	st, err := s.UpsertFeedItems(ctx, []model.Release{rel(5, "Show S01E05")}, keysFromTitle)
	if err != nil || st.Merged != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	h, _ := s.Get(ctx, 5)
	if h.Release.Source != "feed:latest" || h.Release.Snapshot == nil || h.Release.Snapshot.Seeders != 7 {
		t.Fatalf("got %+v", h.Release)
	}
}

func TestWholeWordMatch(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	_, _ = s.UpsertFeedItems(ctx, []model.Release{rel(1, "Paper Chases S01E01"), rel(2, "The Chase S01E01")}, keysFromTitle)
	hits, err := s.Search(ctx, SearchQuery{Tokens: []string{"chase"}})
	if err != nil || len(hits) != 1 || hits[0].Release.TorrentID != 2 {
		t.Fatalf("got %d hits %v", len(hits), err)
	}
}

func TestFiltersAndQualifiers(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	au := rel(1, "Utopia S04E07")
	plain := rel(2, "Utopia S04E07")
	radio := rel(3, "Utopia S04E07")
	radio.Type = "Radio"
	keys := func(r model.Release) model.Keys {
		k := keysFromTitle(r)
		if r.TorrentID == 1 {
			k.Country = "AU"
		}
		d := model.Date{Year: 2026, Month: 11, Day: 29}
		k.AirDate = &d
		return k
	}
	_, _ = s.UpsertFeedItems(ctx, []model.Release{au, plain, radio}, keys)
	ids := func(q SearchQuery) []int64 {
		hs, err := s.Search(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, h := range hs {
			out = append(out, h.Release.TorrentID)
		}
		return out
	}
	allowed := Filter{Types: []string{"HD1080p"}}
	if got := ids(SearchQuery{Tokens: []string{"utopia"}, QualCountry: "NZ", Filter: allowed}); len(got) != 1 || got[0] != 2 {
		t.Fatalf("NZ qualifier: got %v, want only the untagged release", got)
	}
	d := model.Date{Year: 2026, Month: 11, Day: 29}
	if got := ids(SearchQuery{Tokens: []string{"utopia"}, AirDate: &d}); len(got) != 3 {
		t.Fatalf("air date: got %v", got)
	}
	_ = s.MarkGone(ctx, 2, t0)
	if got := ids(SearchQuery{Tokens: []string{"utopia"}, Filter: allowed}); len(got) != 1 || got[0] != 1 {
		t.Fatalf("type allow-list and gone filter: got %v, want [1]", got)
	}
}

func TestCatalogueTVDBNeverOverwritesImport(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	a, b := rel(1, "A S01E01"), rel(2, "B S01E01")
	tv := int64(10)
	b.TVDBID = &tv
	_, _ = s.UpsertFeedItems(ctx, []model.Release{a}, keysFromTitle)
	_, _ = s.UpsertImported(ctx, []model.Release{b}, keysFromTitle)
	match := func(_ *int64, nameFold, _ string) (int64, bool) {
		switch nameFold {
		case " a ":
			return 99, true
		case " b ":
			return 98, true
		}
		return 0, false
	}
	if matched, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, nil, nil, t0, match); err != nil || matched != 1 {
		t.Fatalf("matched=%d err=%v", matched, err)
	}
	ha, _ := s.Get(ctx, 1)
	hb, _ := s.Get(ctx, 2)
	if *ha.Release.TVDBID != 99 || *hb.Release.TVDBID != 10 {
		t.Fatalf("a=%d b=%d", *ha.Release.TVDBID, *hb.Release.TVDBID)
	}
	byID, _ := s.Search(ctx, SearchQuery{TVDBID: &tv})
	if len(byID) != 1 || byID[0].Release.TorrentID != 2 {
		t.Fatalf("tvdb search: %d hits", len(byID))
	}
}

func TestReplaceCatalogueUmbrellaAndTVDBIsAtomic(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	_, _ = s.UpsertFeedItems(ctx, []model.Release{rel(1, "A S01E01")}, keysFromTitle)
	d, _ := model.ParseDate("2026-11-28")
	oldSeries := []Series{{TVDBID: 5, Title: "Old", SeriesType: "standard", TitlesFold: []string{" old "}}}
	oldEps := []UmbrellaEpisode{{TVDBID: 5, Season: 2026, Episode: 62, AirDate: d, Title: "Old Ep"}}
	if _, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, oldSeries, oldEps, t0, func(*int64, string, string) (int64, bool) { return 5, true }); err != nil {
		t.Fatal(err)
	}
	// Make the id update fail after the catalogue and umbrella statements have run.
	if _, err := s.w.ExecContext(ctx, `CREATE TRIGGER fail_tvdb BEFORE UPDATE OF tvdb_id ON releases BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	newSeries := []Series{{TVDBID: 6, Title: "New", SeriesType: "standard", TitlesFold: []string{" new "}}}
	newEps := []UmbrellaEpisode{{TVDBID: 6, Season: 2026, Episode: 1, AirDate: d, Title: "New Ep"}}
	if _, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, newSeries, newEps, t0.Add(time.Hour), func(*int64, string, string) (int64, bool) { return 6, true }); err == nil {
		t.Fatal("expected failure")
	}
	got, at, err := s.Catalogue(ctx)
	if err != nil || len(got) != 1 || got[0].TVDBID != 5 || !at.Equal(t0) {
		t.Fatalf("catalogue changed: %+v %v %v", got, at, err)
	}
	eps, err := s.UmbrellaEpisodes(ctx)
	if err != nil || !slices.Equal(eps, oldEps) {
		t.Fatalf("umbrella episodes changed: %+v %v", eps, err)
	}
	h, _ := s.Get(ctx, 1)
	if h.Release.TVDBID == nil || *h.Release.TVDBID != 5 {
		t.Fatalf("tvdb id changed: %v", h.Release.TVDBID)
	}
}

func TestReplaceCatalogueUmbrellaAndTVDBDiffOnly(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	keysWithCountry := func(r model.Release) model.Keys {
		k := keysFromTitle(r)
		if r.TorrentID == 2 {
			k.Country = "AU"
		}
		return k
	}
	imp := int64(999)
	impRel := rel(5, "Keep S01E01")
	impRel.TVDBID = &imp
	if _, err := s.UpsertFeedItems(ctx, []model.Release{
		rel(1, "Keep S01E01"),
		rel(2, "Change S01E01"),
		rel(3, "Drop S01E01"),
		rel(4, "Add S01E01"),
		rel(6, "Miss S01E01"),
	}, keysWithCountry); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertImported(ctx, []model.Release{impRel}, keysWithCountry); err != nil {
		t.Fatal(err)
	}

	if _, err := s.w.ExecContext(ctx, `
		CREATE TABLE release_updates (n INTEGER NOT NULL);
		INSERT INTO release_updates VALUES (0);
		CREATE TRIGGER count_release_updates AFTER UPDATE ON releases BEGIN
			UPDATE release_updates SET n = n + 1;
		END;
	`); err != nil {
		t.Fatal(err)
	}
	readUpdates := func() int {
		var n int
		if err := s.r.QueryRowContext(ctx, `SELECT n FROM release_updates`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	resetUpdates := func() {
		if _, err := s.w.ExecContext(ctx, `UPDATE release_updates SET n = 0`); err != nil {
			t.Fatal(err)
		}
	}

	match1 := func(_ *int64, nameFold, country string) (int64, bool) {
		switch nameFold {
		case " keep ":
			return 101, true
		case " change ":
			if country == "AU" {
				return 102, true
			}
		case " drop ":
			return 103, true
		}
		return 0, false
	}
	if matched, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, nil, nil, t0, match1); err != nil || matched != 3 {
		t.Fatalf("first replace: matched=%d err=%v", matched, err)
	}
	if got := readUpdates(); got != 3 {
		t.Fatalf("first replace updated %d rows, want 3", got)
	}

	// An unchanged refresh updates zero rows.
	resetUpdates()
	if matched, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, nil, nil, t0.Add(time.Minute), match1); err != nil || matched != 3 {
		t.Fatalf("unchanged replace: matched=%d err=%v", matched, err)
	}
	if got := readUpdates(); got != 0 {
		t.Fatalf("unchanged replace updated %d rows, want 0", got)
	}

	// Keep 1, change 2 (102->202), remove 3 (103->nil), add 4 (nil->104), leave 5 (import) & 6 (miss).
	resetUpdates()
	match2 := func(_ *int64, nameFold, country string) (int64, bool) {
		switch nameFold {
		case " keep ":
			return 101, true
		case " change ":
			if country == "AU" {
				return 202, true
			}
		case " add ":
			return 104, true
		}
		return 0, false
	}
	if matched, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, nil, nil, t0.Add(2*time.Minute), match2); err != nil || matched != 3 {
		t.Fatalf("diff replace: matched=%d err=%v", matched, err)
	}
	if got := readUpdates(); got != 3 {
		t.Fatalf("diff replace updated %d rows, want 3", got)
	}

	want := map[int64]struct {
		id  int64
		src string
	}{
		1: {101, model.TVDBSourceCatalogue},
		2: {202, model.TVDBSourceCatalogue},
		3: {0, ""},
		4: {104, model.TVDBSourceCatalogue},
		5: {999, model.TVDBSourceImport},
		6: {0, ""},
	}
	for id, w := range want {
		h, err := s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var gotID int64
		if h.Release.TVDBID != nil {
			gotID = *h.Release.TVDBID
		}
		if gotID != w.id || h.Release.TVDBSource != w.src {
			t.Errorf("release %d: got (%d, %q), want (%d, %q)", id, gotID, h.Release.TVDBSource, w.id, w.src)
		}
	}
}

func TestRederiveKeysOnlyRewritesStaleRows(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	_, _ = s.UpsertFeedItems(ctx, []model.Release{rel(1, "A S01E01"), rel(2, "B S01E01")}, keysFromTitle)
	if n, err := s.RederiveKeys(ctx, 1, "h1", keysFromTitle, 1); err != nil || n != 0 {
		t.Fatalf("same version rewrote %d rows, %v", n, err)
	}
	v2 := func(r model.Release) model.Keys { k := keysFromTitle(r); k.Version = 2; k.NameFold = " x "; return k }
	if n, err := s.RederiveKeys(ctx, 2, "h1", v2, 1); err != nil || n != 2 {
		t.Fatalf("version bump rewrote %d rows, %v", n, err)
	}
	h, _ := s.Get(ctx, 2)
	if h.Keys.Version != 2 || h.Keys.NameFold != " x " {
		t.Fatalf("got %+v", h.Keys)
	}
}

func TestRederiveKeysPreservesConcurrentRenameAndCountsAffected(t *testing.T) {
	t.Run("concurrent rename between read and write is not overwritten", func(t *testing.T) {
		s, p := open(t)
		ctx := context.Background()
		s2, err := Open(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s2.Close() })

		if _, err := s.UpsertFeedItems(ctx, []model.Release{rel(1, "Old Name S01E01"), rel(2, "Unchanged S01E01")}, keysFromTitle); err != nil {
			t.Fatal(err)
		}
		v2 := func(r model.Release) model.Keys {
			k := keysFromTitle(r)
			k.Version = 2
			return k
		}
		var renamed bool
		var upsertErr error
		rederive := func(r model.Release) model.Keys {
			if r.TorrentID == 1 && !renamed {
				renamed = true
				_, upsertErr = s2.UpsertFeedItems(ctx, []model.Release{rel(1, "New Name S01E01")}, v2)
			}
			return v2(r)
		}
		rewritten, err := s.RederiveKeys(ctx, 2, "h1", rederive, 10)
		if err != nil {
			t.Fatal(err)
		}
		if upsertErr != nil {
			t.Fatal(upsertErr)
		}
		if rewritten != 1 {
			t.Fatalf("rewritten = %d, want 1", rewritten)
		}
		h1, err := s.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if h1.Release.RawTitle != "New Name S01E01" || h1.Keys.NameFold != " new name " || h1.Keys.Version != 2 {
			t.Fatalf("row 1 = %+v / %+v, want renamed title and keys preserved", h1.Release, h1.Keys)
		}
		h2, err := s.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if h2.Keys.NameFold != " unchanged " || h2.Keys.Version != 2 {
			t.Fatalf("row 2 = %+v, want rederived keys", h2.Keys)
		}
	})

	t.Run("concurrent type or category change advances cursor without overwriting", func(t *testing.T) {
		s, p := open(t)
		ctx := context.Background()
		s2, err := Open(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s2.Close() })

		if _, err := s.UpsertFeedItems(ctx, []model.Release{rel(1, "Show S01E01"), rel(2, "Other S01E01")}, keysFromTitle); err != nil {
			t.Fatal(err)
		}
		v1Concurrent := func(r model.Release) model.Keys {
			k := keysFromTitle(r)
			k.NameFold = " concurrent "
			return k
		}
		v2ByType := func(r model.Release) model.Keys {
			k := keysFromTitle(r)
			k.NameFold = " " + strings.ToLower(r.Type) + " "
			k.Version = 2
			return k
		}
		var updated bool
		var upsertErr error
		rederive := func(r model.Release) model.Keys {
			if r.TorrentID == 1 && !updated {
				updated = true
				changed := rel(1, "Show S01E01")
				changed.Type = "HD720p"
				changed.CategoryName = "TV"
				_, upsertErr = s2.UpsertFeedItems(ctx, []model.Release{changed}, v1Concurrent)
			}
			return v2ByType(r)
		}
		// batch=1 exercises cursor advancement even though row 1 stays on norm_version=1.
		rewritten, err := s.RederiveKeys(ctx, 2, "h1", rederive, 1)
		if err != nil {
			t.Fatal(err)
		}
		if upsertErr != nil {
			t.Fatal(upsertErr)
		}
		if rewritten != 1 {
			t.Fatalf("rewritten = %d, want 1", rewritten)
		}
		h1, err := s.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if h1.Release.Type != "HD720p" || h1.Release.CategoryName != "TV" || h1.Keys.NameFold != " concurrent " || h1.Keys.Version != 1 {
			t.Fatalf("row 1 = %+v / %+v, want concurrent update preserved", h1.Release, h1.Keys)
		}
		h2, err := s.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if h2.Keys.NameFold != " hd1080p " || h2.Keys.Version != 2 {
			t.Fatalf("row 2 = %+v, want rederived keys", h2.Keys)
		}
	})
}

func TestStateRoundTripsAndMigrationsRerun(t *testing.T) {
	s, p := open(t)
	ctx := context.Background()
	g := ratelimit.GateState{LastRequestAt: t0, BlockedUntil: t0.Add(time.Hour), Failures: 2, Reason: "rate_limited", AuthFailed: true, AuthKeyFingerprint: "abc"}
	if err := s.SaveGate(ctx, g); err != nil {
		t.Fatal(err)
	}
	fs := FeedState{Feed: "latest", NextPollAt: t0.Add(2 * time.Hour), LastAttemptAt: t0, MaxTorrentID: 42, LastIDs: []int64{40, 41, 42}}
	if err := s.SaveFeedState(ctx, fs); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s2, err := Open(ctx, p)
	if err != nil {
		t.Fatalf("reopen (migrations rerun): %v", err)
	}
	defer func() { _ = s2.Close() }()
	g2, _ := s2.LoadGate(ctx)
	if !g2.BlockedUntil.Equal(g.BlockedUntil) || !g2.AuthFailed || g2.AuthKeyFingerprint != "abc" || g2.Failures != 2 {
		t.Fatalf("gate: %+v", g2)
	}
	fs2, _ := s2.FeedState(ctx, "latest")
	if !fs2.NextPollAt.Equal(fs.NextPollAt) || fs2.MaxTorrentID != 42 || len(fs2.LastIDs) != 3 {
		t.Fatalf("feed: %+v", fs2)
	}
}

func TestBackupIsOpenableCopy(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	_, _ = s.UpsertFeedItems(ctx, []model.Release{rel(1, "A S01E01"), rel(2, "B S01E01")}, keysFromTitle)
	dest := filepath.Join(t.TempDir(), "copy.db")
	if err := s.Backup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	c, err := Open(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if n, _ := c.Count(ctx); n != 2 {
		t.Fatalf("copy holds %d rows", n)
	}
}

func TestEachFirstSeenSince(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	at := func(id int64, title string, seen time.Duration) model.Release {
		r := rel(id, title)
		r.FirstSeenAt = t0.Add(seen)
		return r
	}
	rs := []model.Release{at(1, "Old S01E01", -48*time.Hour), at(2, "Edge S01E01", -24*time.Hour), at(4, "Same B S01E01", -time.Hour), at(3, "Same A S01E01", -time.Hour), at(5, "New S01E01", 0)}
	if _, err := s.UpsertFeedItems(ctx, rs, keysFromTitle); err != nil {
		t.Fatal(err)
	}
	var got []int64
	err := s.EachFirstSeenSince(ctx, t0.Add(-24*time.Hour), func(h Hit) error {
		got = append(got, h.Release.TorrentID)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{5, 4, 3, 2} // newest first seen first, then torrent id, both descending
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	stop := errors.New("stop")
	calls := 0
	err = s.EachFirstSeenSince(ctx, t0.Add(-48*time.Hour), func(Hit) error {
		calls++
		return stop
	})
	if !errors.Is(err, stop) || calls != 1 {
		t.Errorf("err = %v after %d calls, want the callback error after 1", err, calls)
	}
}

func TestCountItemsCountsTwins(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	twin := func(r model.Release) model.Keys {
		k := keysFromTitle(r)
		if r.TorrentID == 1 {
			k.Forms = model.FormStandard | model.FormDaily
		}
		return k
	}
	_, _ = s.UpsertFeedItems(ctx, []model.Release{rel(1, "A S01E01"), rel(2, "B S01E01")}, twin)
	r, tw, err := s.CountItems(ctx, Filter{}, int(model.FormStandard|model.FormDaily))
	if err != nil || r != 2 || tw != 1 {
		t.Fatalf("releases %d twins %d %v", r, tw, err)
	}
}

func TestGateTimesKeepSubsecondPrecision(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	at := t0.Add(900 * time.Millisecond)
	if err := s.SaveGate(ctx, ratelimit.GateState{LastRequestAt: at, BlockedUntil: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	g, err := s.LoadGate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !g.LastRequestAt.Equal(at) || !g.BlockedUntil.Equal(at.Add(time.Hour)) {
		t.Fatalf("restored %s / %s, want %s", g.LastRequestAt, g.BlockedUntil, at)
	}
}

func TestFeedStateTimesKeepSubsecondPrecision(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	at := t0.Add(900 * time.Millisecond)
	in := FeedState{Feed: "latest", NextPollAt: at.Add(30 * time.Minute), LastAttemptAt: at, LastSuccessAt: at.Add(-time.Minute)}
	if err := s.SaveFeedState(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := s.FeedState(ctx, "latest")
	if err != nil {
		t.Fatal(err)
	}
	if !got.NextPollAt.Equal(in.NextPollAt) || !got.LastAttemptAt.Equal(in.LastAttemptAt) || !got.LastSuccessAt.Equal(in.LastSuccessAt) {
		t.Fatalf("restored %s / %s / %s, want %s / %s / %s", got.NextPollAt, got.LastAttemptAt, got.LastSuccessAt, in.NextPollAt, in.LastAttemptAt, in.LastSuccessAt)
	}
}

func TestFeedUpsertClearsGoneAt(t *testing.T) {
	ctx := context.Background()

	t.Run("merged from import", func(t *testing.T) {
		s, _ := open(t)
		if _, err := s.UpsertImported(ctx, []model.Release{rel(1, "Alpha Programme S01E01")}, keysFromTitle); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkGone(ctx, 1, t0); err != nil {
			t.Fatal(err)
		}
		st, err := s.UpsertFeedItems(ctx, []model.Release{rel(1, "Alpha Programme S01E01")}, keysFromTitle)
		if err != nil || st.Merged != 1 {
			t.Fatalf("upsert: %+v %v", st, err)
		}
		h, err := s.Get(ctx, 1)
		if err != nil || h.Release.GoneAt != nil || h.Release.Source != "feed:latest" {
			t.Fatalf("after merge: gone_at=%v source=%q err=%v", h.Release.GoneAt, h.Release.Source, err)
		}
		if hits, err := s.Search(ctx, SearchQuery{Tokens: []string{"alpha", "programme"}}); err != nil || len(hits) != 1 || hits[0].Release.TorrentID != 1 {
			t.Fatalf("search after merge: hits=%d err=%v", len(hits), err)
		}
	})

	t.Run("renamed", func(t *testing.T) {
		s, _ := open(t)
		if _, err := s.UpsertFeedItems(ctx, []model.Release{rel(2, "Old Programme S01E01")}, keysFromTitle); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkGone(ctx, 2, t0); err != nil {
			t.Fatal(err)
		}
		st, err := s.UpsertFeedItems(ctx, []model.Release{rel(2, "New Programme S01E01")}, keysFromTitle)
		if err != nil || st.Renamed != 1 {
			t.Fatalf("upsert: %+v %v", st, err)
		}
		h, err := s.Get(ctx, 2)
		if err != nil || h.Release.GoneAt != nil || h.Release.RawTitle != "New Programme S01E01" {
			t.Fatalf("after rename: gone_at=%v title=%q err=%v", h.Release.GoneAt, h.Release.RawTitle, err)
		}
		if hits, err := s.Search(ctx, SearchQuery{Tokens: []string{"new", "programme"}}); err != nil || len(hits) != 1 || hits[0].Release.TorrentID != 2 {
			t.Fatalf("search after rename: hits=%d err=%v", len(hits), err)
		}
	})

	t.Run("merely seen again", func(t *testing.T) {
		s, _ := open(t)
		if _, err := s.UpsertFeedItems(ctx, []model.Release{rel(3, "Seen Programme S01E01")}, keysFromTitle); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkGone(ctx, 3, t0); err != nil {
			t.Fatal(err)
		}
		st, err := s.UpsertFeedItems(ctx, []model.Release{rel(3, "Seen Programme S01E01")}, keysFromTitle)
		if err != nil || st.Seen != 1 {
			t.Fatalf("upsert: %+v %v", st, err)
		}
		h, err := s.Get(ctx, 3)
		if err != nil || h.Release.GoneAt != nil || h.Release.SeenCount != 2 {
			t.Fatalf("after seen: gone_at=%v seen_count=%d err=%v", h.Release.GoneAt, h.Release.SeenCount, err)
		}
		if hits, err := s.Search(ctx, SearchQuery{Tokens: []string{"seen", "programme"}}); err != nil || len(hits) != 1 || hits[0].Release.TorrentID != 3 {
			t.Fatalf("search after seen: hits=%d err=%v", len(hits), err)
		}
	})

	t.Run("import never clears gone_at", func(t *testing.T) {
		s, _ := open(t)
		if _, err := s.UpsertFeedItems(ctx, []model.Release{rel(4, "Feed Gone S01E01")}, keysFromTitle); err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpsertImported(ctx, []model.Release{rel(5, "Import Gone S01E01")}, keysFromTitle); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkGone(ctx, 4, t0); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkGone(ctx, 5, t0); err != nil {
			t.Fatal(err)
		}

		tvdb := int64(888)
		fillFeed := rel(4, "Feed Gone S01E01")
		fillFeed.TVDBID = &tvdb
		infohash := "0123456789abcdef0123456789abcdef01234567"
		fillImport := rel(5, "Import Gone S01E01")
		fillImport.Infohash = &infohash

		st, err := s.UpsertImported(ctx, []model.Release{fillFeed, fillImport}, keysFromTitle)
		if err != nil || st.Filled != 2 {
			t.Fatalf("fill import: %+v %v", st, err)
		}
		if st, err := s.UpsertImported(ctx, []model.Release{fillFeed, fillImport}, keysFromTitle); err != nil || st.Duplicate != 2 {
			t.Fatalf("duplicate import: %+v %v", st, err)
		}
		for _, id := range []int64{4, 5} {
			h, err := s.Get(ctx, id)
			if err != nil || h.Release.GoneAt == nil {
				t.Fatalf("id %d: gone_at=%v err=%v, want gone_at preserved", id, h.Release.GoneAt, err)
			}
		}
		if hits, err := s.Search(ctx, SearchQuery{Tokens: []string{"gone"}}); err != nil || len(hits) != 0 {
			t.Fatalf("search returned gone releases after import: %d hits, err=%v", len(hits), err)
		}
	})
}

func TestTMDBImportFillAndFeedPrecedence(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)

	// Store catalogue: tmdb 555 -> tvdb 200 (different from name match 100); tmdb 777 is ambiguous (300 & 301).
	catSeries := []Series{
		{TVDBID: 100, TMDBID: 0, Title: "Show A", SeriesType: "standard", TitlesFold: []string{" show a "}},
		{TVDBID: 200, TMDBID: 555, Title: "Show B", SeriesType: "standard", TitlesFold: []string{" show b "}},
		{TVDBID: 300, TMDBID: 777, Title: "Ambiguous One", SeriesType: "standard", TitlesFold: []string{" ambiguous one "}},
		{TVDBID: 301, TMDBID: 777, Title: "Ambiguous Two", SeriesType: "standard", TitlesFold: []string{" ambiguous two "}},
	}
	if _, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, catSeries, nil, t0, nil); err != nil {
		t.Fatal(err)
	}
	gotCat, _, err := s.Catalogue(ctx)
	if err != nil || len(gotCat) != 4 || gotCat[1].TMDBID != 555 {
		t.Fatalf("stored catalogue TMDBID lost: %+v %v", gotCat, err)
	}

	// Feed item 1 matched by name (tvdb 100), missing tmdb_id.
	feed1 := rel(1, "Show A S01E01")
	id100 := int64(100)
	feed1.TVDBID, feed1.TVDBSource = &id100, model.TVDBSourceCatalogue
	// Feed item 2 has an import tvdb_id (999), missing tmdb_id.
	feed2 := rel(2, "Show A S01E02")
	id999 := int64(999)
	feed2.TVDBID, feed2.TVDBSource = &id999, model.TVDBSourceImport
	// Feed item 3 matched by name (tvdb 100), missing tmdb_id, will get ambiguous tmdb_id 777.
	feed3 := rel(3, "Show A S01E03")
	feed3.TVDBID, feed3.TVDBSource = &id100, model.TVDBSourceCatalogue
	if _, err := s.UpsertFeedItems(ctx, []model.Release{feed1, feed2, feed3}, keysFromTitle); err != nil {
		t.Fatal(err)
	}

	tmdb555 := int64(555)
	tmdb777 := int64(777)
	imp1 := rel(1, "Show A S01E01")
	imp1.TMDBID = &tmdb555
	imp2 := rel(2, "Show A S01E02")
	imp2.TMDBID = &tmdb555
	imp3 := rel(3, "Show A S01E03")
	imp3.TMDBID = &tmdb777
	st, err := s.UpsertImported(ctx, []model.Release{imp1, imp2, imp3}, keysFromTitle)
	if err != nil || st.Filled != 3 {
		t.Fatalf("first import fill: %+v %v", st, err)
	}

	// Second identical import changes nothing.
	st2, err := s.UpsertImported(ctx, []model.Release{imp1, imp2, imp3}, keysFromTitle)
	if err != nil || st2.Duplicate != 3 || st2.Filled != 0 {
		t.Fatalf("second identical import: %+v %v", st2, err)
	}

	// Existing non-null tmdb_id is never overwritten by a later import with a different tmdb_id.
	tmdb666 := int64(666)
	imp1Other := rel(1, "Show A S01E01")
	imp1Other.TMDBID = &tmdb666
	if st3, err := s.UpsertImported(ctx, []model.Release{imp1Other}, keysFromTitle); err != nil || st3.Duplicate != 1 || st3.Filled != 0 {
		t.Fatalf("overwrite existing tmdb_id: %+v %v", st3, err)
	}

	// Check precedence after import:
	// 1: TMDB match (200, catalogue) replaced name match (100).
	// 2: import TVDB (999, import) kept over TMDB (555 -> 200).
	// 3: ambiguous TMDB (777) kept name match (100, catalogue).
	h1, _ := s.Get(ctx, 1)
	h2, _ := s.Get(ctx, 2)
	h3, _ := s.Get(ctx, 3)
	if h1.Release.TMDBID == nil || *h1.Release.TMDBID != 555 || h1.Release.TVDBID == nil || *h1.Release.TVDBID != 200 || h1.Release.TVDBSource != model.TVDBSourceCatalogue {
		t.Fatalf("release 1: tmdb=%v tvdb=%v src=%q", h1.Release.TMDBID, h1.Release.TVDBID, h1.Release.TVDBSource)
	}
	if h2.Release.TMDBID == nil || *h2.Release.TMDBID != 555 || h2.Release.TVDBID == nil || *h2.Release.TVDBID != 999 || h2.Release.TVDBSource != model.TVDBSourceImport {
		t.Fatalf("release 2: tmdb=%v tvdb=%v src=%q", h2.Release.TMDBID, h2.Release.TVDBID, h2.Release.TVDBSource)
	}
	if h3.Release.TMDBID == nil || *h3.Release.TMDBID != 777 || h3.Release.TVDBID == nil || *h3.Release.TVDBID != 100 || h3.Release.TVDBSource != model.TVDBSourceCatalogue {
		t.Fatalf("release 3: tmdb=%v tvdb=%v src=%q", h3.Release.TMDBID, h3.Release.TVDBID, h3.Release.TVDBSource)
	}

	// Later feed poll tries to set name match (100) on all three:
	// 1 keeps TMDB match (200), 2 keeps import (999), 3 uses name match (100).
	poll1, poll2, poll3 := rel(1, "Show A S01E01"), rel(2, "Show A S01E02"), rel(3, "Show A S01E03")
	poll1.TVDBID, poll1.TVDBSource = &id100, model.TVDBSourceCatalogue
	poll2.TVDBID, poll2.TVDBSource = &id100, model.TVDBSourceCatalogue
	poll3.TVDBID, poll3.TVDBSource = &id100, model.TVDBSourceCatalogue
	if _, err := s.UpsertFeedItems(ctx, []model.Release{poll1, poll2, poll3}, keysFromTitle); err != nil {
		t.Fatal(err)
	}
	h1, _ = s.Get(ctx, 1)
	h2, _ = s.Get(ctx, 2)
	h3, _ = s.Get(ctx, 3)
	if *h1.Release.TVDBID != 200 || h1.Release.TVDBSource != model.TVDBSourceCatalogue {
		t.Fatalf("feed poll replaced TMDB match on release 1: tvdb=%d src=%q", *h1.Release.TVDBID, h1.Release.TVDBSource)
	}
	if *h2.Release.TVDBID != 999 || h2.Release.TVDBSource != model.TVDBSourceImport {
		t.Fatalf("feed poll replaced import id on release 2: tvdb=%d src=%q", *h2.Release.TVDBID, h2.Release.TVDBSource)
	}
	if *h3.Release.TVDBID != 100 || h3.Release.TVDBSource != model.TVDBSourceCatalogue {
		t.Fatalf("feed poll lost name match fallback on release 3: tvdb=%d src=%q", *h3.Release.TVDBID, h3.Release.TVDBSource)
	}
}

func TestInternalFlagPersistenceAndUpserts(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	yes, no := true, false

	// 1. Seed a feed row with nil internal, and an imported row with internal=true and internal=false.
	if _, err := s.UpsertFeedItems(ctx, []model.Release{rel(1, "Feed Show S01E01")}, keysFromTitle); err != nil {
		t.Fatal(err)
	}
	imp2 := rel(2, "Imported True S01E02")
	imp2.Internal = &yes
	imp3 := rel(3, "Imported False S01E03")
	imp3.Internal = &no
	imp4 := rel(4, "Imported Nil S01E04")
	if st, err := s.UpsertImported(ctx, []model.Release{imp2, imp3, imp4}, keysFromTitle); err != nil || st.New != 3 {
		t.Fatalf("seed import: %+v %v", st, err)
	}

	assertInternal := func(id int64, want *bool) {
		t.Helper()
		h, err := s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if (h.Release.Internal == nil) != (want == nil) || (want != nil && *h.Release.Internal != *want) {
			t.Fatalf("release %d internal = %v, want %v", id, h.Release.Internal, want)
		}
	}
	assertInternal(1, nil)
	assertInternal(2, &yes)
	assertInternal(3, &no)
	assertInternal(4, nil)

	// Search returns the same internal flags via scanHit.
	hits, err := s.Search(ctx, SearchQuery{})
	if err != nil || len(hits) != 4 {
		t.Fatalf("search: len=%d err=%v", len(hits), err)
	}

	// 2. Importing over an existing feed row fills missing internal.
	imp1 := rel(1, "Feed Show S01E01")
	imp1.Internal = &yes
	if st, err := s.UpsertImported(ctx, []model.Release{imp1}, keysFromTitle); err != nil || st.Filled != 1 {
		t.Fatalf("fill feed row: %+v %v", st, err)
	}
	assertInternal(1, &yes)

	// 3. Second identical import changes nothing (Duplicate, Filled=0).
	if st, err := s.UpsertImported(ctx, []model.Release{imp1, imp2, imp3, imp4}, keysFromTitle); err != nil || st.Duplicate != 4 || st.Filled != 0 {
		t.Fatalf("second identical import: %+v %v", st, err)
	}

	// 4. Existing non-null internal (true or false) is never overwritten by a later import.
	flip1 := rel(1, "Feed Show S01E01")
	flip1.Internal = &no
	flip3 := rel(3, "Imported False S01E03")
	flip3.Internal = &yes
	if st, err := s.UpsertImported(ctx, []model.Release{flip1, flip3}, keysFromTitle); err != nil || st.Duplicate != 2 || st.Filled != 0 {
		t.Fatalf("overwrite attempt: %+v %v", st, err)
	}
	assertInternal(1, &yes)
	assertInternal(3, &no)

	// 5. Later feed polls across all 3 update paths keep internal:
	// - release 2: import -> feed merge
	// - release 1: repeat sight, then rename
	// - release 3: import -> feed merge
	if st, err := s.UpsertFeedItems(ctx, []model.Release{
		rel(1, "Feed Show S01E01"),
		rel(2, "Imported True S01E02"),
		rel(3, "Imported False S01E03"),
	}, keysFromTitle); err != nil || st.Seen != 1 || st.Merged != 2 {
		t.Fatalf("feed poll 1: %+v %v", st, err)
	}
	if st, err := s.UpsertFeedItems(ctx, []model.Release{
		rel(1, "Feed Show Renamed S01E01"),
	}, keysFromTitle); err != nil || st.Renamed != 1 {
		t.Fatalf("feed rename: %+v %v", st, err)
	}
	assertInternal(1, &yes)
	assertInternal(2, &yes)
	assertInternal(3, &no)
}

func TestFeedUpsertRefreshesMetadataAndKeys(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)

	intPtr := func(v int) *int { return &v }
	int64Ptr := func(v int64) *int64 { return &v }
	strPtr := func(v string) *string { return &v }
	boolPtr := func(v bool) *bool { return &v }

	keysFromTitleAndType := func(r model.Release) model.Keys {
		k := keysFromTitle(r)
		if r.Type == "Season" {
			k.IsPack = true
			k.Forms = model.FormPack
		}
		return k
	}

	seed1 := rel(1, "First Program S01E01")
	seed1.CategoryID = intPtr(10)
	seed1.CategoryName = "TV"
	seed1.Type = "HD1080p"
	seed1.SizeBytes = 1 << 30
	seed1.Uploader = strPtr("alice")
	seed1.PublishedAt = t0
	seed1.InfoURL = "https://tracker.example.invalid/1"
	seed1.Freeleech = boolPtr(true)
	seed1.DoubleUpload = boolPtr(false)

	seed2 := rel(2, "Second Program S01E01")
	seed2.CategoryID = intPtr(10)
	seed2.CategoryName = "TV"
	seed2.Type = "HD1080p"
	seed2.SizeBytes = 1 << 30
	seed2.Uploader = strPtr("alice")
	seed2.PublishedAt = t0
	seed2.InfoURL = "https://tracker.example.invalid/2"
	seed2.Freeleech = boolPtr(true)
	seed2.DoubleUpload = boolPtr(false)

	if st, err := s.UpsertFeedItems(ctx, []model.Release{seed1, seed2}, keysFromTitleAndType); err != nil || st.New != 2 {
		t.Fatalf("seed feed: %+v %v", st, err)
	}

	imp1 := rel(1, "First Program S01E01")
	imp1.Internal = boolPtr(true)
	imp1.Infohash = strPtr(strings.Repeat("11", 20))
	imp1.Snapshot = &model.Snapshot{Seeders: 7, Leechers: 2, Completed: 5, ObservedAt: t0}
	imp1.TMDBID = int64Ptr(555)
	imp1.TVDBID = int64Ptr(999)
	imp1.TVDBSource = model.TVDBSourceImport

	imp2 := rel(2, "Second Program S01E01")
	imp2.Internal = boolPtr(false)
	imp2.Infohash = strPtr(strings.Repeat("22", 20))
	imp2.Snapshot = &model.Snapshot{Seeders: 9, Leechers: 1, Completed: 3, ObservedAt: t0}
	imp2.TMDBID = int64Ptr(666)
	imp2.TVDBID = int64Ptr(888)
	imp2.TVDBSource = model.TVDBSourceImport

	if st, err := s.UpsertImported(ctx, []model.Release{imp1, imp2}, keysFromTitleAndType); err != nil || st.Filled != 2 {
		t.Fatalf("fill import fields: %+v %v", st, err)
	}

	t.Run("unchanged title", func(t *testing.T) {
		upd := rel(1, "First Program S01E01")
		upd.CategoryID = intPtr(20)
		upd.CategoryName = "Boxset"
		upd.Type = "Season"
		upd.SizeBytes = 2 << 30
		upd.Uploader = strPtr("bob")
		upd.PublishedAt = t0.Add(5 * time.Minute)
		upd.InfoURL = "https://tracker.example.invalid/1/updated"
		upd.Freeleech = nil
		upd.DoubleUpload = boolPtr(true)
		upd.LastSeenAt = t0.Add(time.Hour)

		st, err := s.UpsertFeedItems(ctx, []model.Release{upd}, keysFromTitleAndType)
		if err != nil || st.Seen != 1 || st.Renamed != 0 || st.Merged != 0 {
			t.Fatalf("upsert unchanged: %+v %v", st, err)
		}

		h, err := s.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		got := h.Release
		if got.CategoryID == nil || *got.CategoryID != 20 || got.CategoryName != "Boxset" || got.Type != "Season" ||
			got.SizeBytes != 2<<30 || got.Uploader == nil || *got.Uploader != "bob" ||
			!got.PublishedAt.Equal(t0.Add(5*time.Minute)) || got.InfoURL != "https://tracker.example.invalid/1/updated" ||
			got.Freeleech != nil || got.DoubleUpload == nil || !*got.DoubleUpload {
			t.Fatalf("metadata not refreshed: %+v", got)
		}
		if !h.Keys.IsPack || h.Keys.Forms != model.FormPack {
			t.Fatalf("search keys not refreshed: %+v", h.Keys)
		}
		if !got.FirstSeenAt.Equal(t0) || got.SeenCount != 2 ||
			got.Internal == nil || !*got.Internal ||
			got.Infohash == nil || *got.Infohash != strings.Repeat("11", 20) ||
			got.Snapshot == nil || got.Snapshot.Seeders != 7 ||
			got.TMDBID == nil || *got.TMDBID != 555 ||
			got.TVDBID == nil || *got.TVDBID != 999 || got.TVDBSource != model.TVDBSourceImport {
			t.Fatalf("preserved fields changed: %+v", got)
		}

		if hits, err := s.Search(ctx, SearchQuery{Filter: Filter{Types: []string{"Season"}}}); err != nil || len(hits) != 1 || hits[0].Release.TorrentID != 1 {
			t.Fatalf("search by updated type: hits=%+v err=%v", hits, err)
		}
		if hits, err := s.Search(ctx, SearchQuery{Filter: Filter{Types: []string{"HD1080p"}}}); err != nil || len(hits) != 1 || hits[0].Release.TorrentID != 2 {
			t.Fatalf("search by old type still matched release 1: hits=%+v err=%v", hits, err)
		}
		if hits, err := s.Search(ctx, SearchQuery{Filter: Filter{ExcludeCategoryIDs: []int{20}}}); err != nil || len(hits) != 1 || hits[0].Release.TorrentID != 2 {
			t.Fatalf("exclude updated category id: hits=%+v err=%v", hits, err)
		}
	})

	t.Run("changed title", func(t *testing.T) {
		upd := rel(2, "Second Program Renamed S02E01")
		upd.CategoryID = intPtr(30)
		upd.CategoryName = "Packs"
		upd.Type = "Season"
		upd.SizeBytes = 3 << 30
		upd.Uploader = nil
		upd.PublishedAt = t0.Add(10 * time.Minute)
		upd.InfoURL = "https://tracker.example.invalid/2/updated"
		upd.Freeleech = boolPtr(false)
		upd.DoubleUpload = boolPtr(true)
		upd.LastSeenAt = t0.Add(2 * time.Hour)

		st, err := s.UpsertFeedItems(ctx, []model.Release{upd}, keysFromTitleAndType)
		if err != nil || st.Renamed != 1 || st.Seen != 0 || st.Merged != 0 {
			t.Fatalf("upsert renamed: %+v %v", st, err)
		}

		h, err := s.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		got := h.Release
		if got.RawTitle != "Second Program Renamed S02E01" ||
			got.CategoryID == nil || *got.CategoryID != 30 || got.CategoryName != "Packs" || got.Type != "Season" ||
			got.SizeBytes != 3<<30 || got.Uploader != nil ||
			!got.PublishedAt.Equal(t0.Add(10*time.Minute)) || got.InfoURL != "https://tracker.example.invalid/2/updated" ||
			got.Freeleech == nil || *got.Freeleech || got.DoubleUpload == nil || !*got.DoubleUpload {
			t.Fatalf("metadata not refreshed on rename: %+v", got)
		}
		if h.Keys.NameFold != " second program renamed " || !h.Keys.IsPack || h.Keys.Forms != model.FormPack {
			t.Fatalf("search keys not refreshed on rename: %+v", h.Keys)
		}
		if !got.FirstSeenAt.Equal(t0) || got.SeenCount != 2 ||
			got.Internal == nil || *got.Internal ||
			got.Infohash == nil || *got.Infohash != strings.Repeat("22", 20) ||
			got.Snapshot == nil || got.Snapshot.Seeders != 9 ||
			got.TMDBID == nil || *got.TMDBID != 666 ||
			got.TVDBID == nil || *got.TVDBID != 888 || got.TVDBSource != model.TVDBSourceImport {
			t.Fatalf("preserved fields changed on rename: %+v", got)
		}
	})
}

func TestFeedUpsertClearsStaleCatalogueTVDBOnUnmatchedRename(t *testing.T) {
	ctx := context.Background()
	int64Ptr := func(v int64) *int64 { return &v }

	t.Run("with stored catalogue", func(t *testing.T) {
		s, _ := open(t)
		catSeries := []Series{
			{TVDBID: 100, TMDBID: 0, Title: "Show A", SeriesType: "standard", TitlesFold: []string{" show a "}},
			{TVDBID: 200, TMDBID: 555, Title: "Show B", SeriesType: "standard", TitlesFold: []string{" show b "}},
		}
		if _, err := s.ReplaceCatalogueUmbrellaAndTVDB(ctx, catSeries, nil, t0, nil); err != nil {
			t.Fatal(err)
		}

		// 1: catalogue name match -> will be renamed to unmatched title (should clear).
		r1 := rel(1, "Show A S01E01")
		r1.TVDBID, r1.TVDBSource = int64Ptr(100), model.TVDBSourceCatalogue
		// 2: imported id -> will be renamed to unmatched title (should keep).
		r2 := rel(2, "Show A S01E02")
		r2.TVDBID, r2.TVDBSource = int64Ptr(999), model.TVDBSourceImport
		// 3: TMDB-resolved id -> will be renamed to unmatched title (should keep).
		r3 := rel(3, "Show A S01E03")
		r3.TMDBID = int64Ptr(555)
		r3.TVDBID, r3.TVDBSource = int64Ptr(200), model.TVDBSourceCatalogue
		// 4: catalogue name match -> poll with unchanged title and nil TVDBID (should keep).
		r4 := rel(4, "Show A S01E04")
		r4.TVDBID, r4.TVDBSource = int64Ptr(100), model.TVDBSourceCatalogue
		// 5: catalogue name match -> renamed to matched title Show B (should update to 200).
		r5 := rel(5, "Show A S01E05")
		r5.TVDBID, r5.TVDBSource = int64Ptr(100), model.TVDBSourceCatalogue

		if _, err := s.UpsertFeedItems(ctx, []model.Release{r1, r2, r3, r4, r5}, keysFromTitle); err != nil {
			t.Fatal(err)
		}

		u1 := rel(1, "Unmatched Release S01E01")
		u2 := rel(2, "Unmatched Release S01E02")
		u3 := rel(3, "Unmatched Release S01E03")
		u4 := rel(4, "Show A S01E04")
		u5 := rel(5, "Show B S01E05")
		u5.TVDBID, u5.TVDBSource = int64Ptr(200), model.TVDBSourceCatalogue

		if _, err := s.UpsertFeedItems(ctx, []model.Release{u1, u2, u3, u4, u5}, keysFromTitle); err != nil {
			t.Fatal(err)
		}

		h1, _ := s.Get(ctx, 1)
		if h1.Release.TVDBID != nil || h1.Release.TVDBSource != "" {
			t.Fatalf("release 1 unmatched rename kept stale catalogue tvdb: (%v, %q), want (nil, \"\")", h1.Release.TVDBID, h1.Release.TVDBSource)
		}
		h2, _ := s.Get(ctx, 2)
		if h2.Release.TVDBID == nil || *h2.Release.TVDBID != 999 || h2.Release.TVDBSource != model.TVDBSourceImport {
			t.Fatalf("release 2 import tvdb changed: (%v, %q), want (999, %q)", h2.Release.TVDBID, h2.Release.TVDBSource, model.TVDBSourceImport)
		}
		h3, _ := s.Get(ctx, 3)
		if h3.Release.TVDBID == nil || *h3.Release.TVDBID != 200 || h3.Release.TVDBSource != model.TVDBSourceCatalogue {
			t.Fatalf("release 3 TMDB-resolved tvdb changed: (%v, %q), want (200, %q)", h3.Release.TVDBID, h3.Release.TVDBSource, model.TVDBSourceCatalogue)
		}
		h4, _ := s.Get(ctx, 4)
		if h4.Release.TVDBID == nil || *h4.Release.TVDBID != 100 || h4.Release.TVDBSource != model.TVDBSourceCatalogue {
			t.Fatalf("release 4 unchanged-title tvdb changed: (%v, %q), want (100, %q)", h4.Release.TVDBID, h4.Release.TVDBSource, model.TVDBSourceCatalogue)
		}
		h5, _ := s.Get(ctx, 5)
		if h5.Release.TVDBID == nil || *h5.Release.TVDBID != 200 || h5.Release.TVDBSource != model.TVDBSourceCatalogue {
			t.Fatalf("release 5 matched rename tvdb = (%v, %q), want (200, %q)", h5.Release.TVDBID, h5.Release.TVDBSource, model.TVDBSourceCatalogue)
		}
	})

	t.Run("without stored catalogue", func(t *testing.T) {
		s, _ := open(t)
		r1 := rel(1, "Show A S01E01")
		r1.TVDBID, r1.TVDBSource = int64Ptr(100), model.TVDBSourceCatalogue
		if _, err := s.UpsertFeedItems(ctx, []model.Release{r1}, keysFromTitle); err != nil {
			t.Fatal(err)
		}

		u1 := rel(1, "Unmatched Release S01E01")
		if _, err := s.UpsertFeedItems(ctx, []model.Release{u1}, keysFromTitle); err != nil {
			t.Fatal(err)
		}
		h1, _ := s.Get(ctx, 1)
		if h1.Release.TVDBID == nil || *h1.Release.TVDBID != 100 || h1.Release.TVDBSource != model.TVDBSourceCatalogue {
			t.Fatalf("release 1 without catalogue lost tvdb: (%v, %q), want (100, %q)", h1.Release.TVDBID, h1.Release.TVDBSource, model.TVDBSourceCatalogue)
		}
	})
}
