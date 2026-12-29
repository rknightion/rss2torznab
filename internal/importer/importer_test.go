package importer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/store"
)

var testSite = config.Site{
	BaseURL:    "https://tracker.example.invalid",
	Categories: []config.Category{{ID: 30, Name: "Soaps"}, {ID: 44, Name: "Movies"}},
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

func keysFunc(t *testing.T, calls *int) store.KeysFunc {
	t.Helper()
	prof, err := normalise.ProfileFromConfig(config.Site{ReleaseGroup: "EXAMPLEGRP"})
	if err != nil {
		t.Fatal(err)
	}
	return func(r model.Release) model.Keys {
		if calls != nil {
			*calls++
		}
		return normalise.Parse(r, prof).Keys()
	}
}

// copyTestdata copies a sample into a temp dir, so the rejects file lands there.
func copyTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func readRejects(t *testing.T, path string) []struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
} {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []struct {
		Line   int    `json:"line"`
		Reason string `json:"reason"`
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r struct {
			Line   int    `json:"line"`
			Reason string `json:"reason"`
		}
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("bad rejects line %q: %v", sc.Text(), err)
		}
		out = append(out, r)
	}
	return out
}

func TestImportTwiceGivesAllDuplicates(t *testing.T) {
	for _, name := range []string{"sample.jsonl", "sample.csv"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			st := openStore(t)
			path := copyTestdata(t, name)
			im := New(st, keysFunc(t, nil), testSite)

			first, err := im.Import(ctx, path, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if first.New != 8 || first.Duplicate != 0 || first.Rejected != 2 {
				t.Fatalf("first run: %+v", first)
			}
			second, err := im.Import(ctx, path, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if second.New != 0 || second.Duplicate != 8 || second.Rejected != 2 || second.Filled != 0 {
				t.Fatalf("second run: %+v", second)
			}
			if n, _ := st.Count(ctx); n != 8 {
				t.Fatalf("store holds %d releases, want 8", n)
			}
		})
	}
}

func TestImportTitleLength(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	const row = `{"torrent_id":%d,"title":%q,"published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1024}` + "\n"
	title := strings.Repeat("é", 512)
	path := filepath.Join(t.TempDir(), "titles.jsonl")
	body := fmt.Sprintf(row, 1, title) + fmt.Sprintf(row, 2, title+"x")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := New(st, keysFunc(t, nil), testSite).Import(ctx, path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 1 || res.Rejected != 1 {
		t.Fatalf("import added %d and rejected %d, want 1 added and 1 rejected", res.New, res.Rejected)
	}
	hit, err := st.Get(ctx, 1)
	if err != nil || hit.Release.RawTitle != title {
		t.Fatalf("the title at the length limit was not retained: %v", err)
	}
	if rejects := readRejects(t, res.RejectsPath); len(rejects) != 1 || rejects[0].Line != 2 || rejects[0].Reason != "title: must be at most 1024 bytes" {
		t.Errorf("rejects = %+v, want the title length reason for line 2", rejects)
	}
}

func TestImportFieldsAreStored(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	im := New(st, keysFunc(t, nil), testSite)
	if _, err := im.Import(ctx, copyTestdata(t, "sample.jsonl"), Options{}); err != nil {
		t.Fatal(err)
	}
	h, err := st.Get(ctx, 5001)
	if err != nil {
		t.Fatal(err)
	}
	r := h.Release
	if r.Source != "import" || r.SizeBytes != 1288490188 || r.Type != "HD1080p" || r.CategoryName != "Soaps" || r.CategoryID == nil || *r.CategoryID != 30 {
		t.Errorf("release 5001: %+v", r)
	}
	if r.TVDBID == nil || *r.TVDBID != 1001 || r.TVDBSource != model.TVDBSourceImport || r.Infohash == nil || *r.Infohash != strings.Repeat("11", 20) {
		t.Errorf("release 5001 ids: %v %q %v", r.TVDBID, r.TVDBSource, r.Infohash)
	}
	if r.Snapshot == nil || r.Snapshot.Seeders != 12 || r.Snapshot.Leechers != 1 || r.Snapshot.Completed != 340 || !r.Snapshot.ObservedAt.Equal(time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("snapshot: %+v", r.Snapshot)
	}
	if r.Uploader == nil || *r.Uploader != "uploader-a" || !r.PublishedAt.Equal(time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)) {
		t.Errorf("uploader/published: %v %v", r.Uploader, r.PublishedAt)
	}
	// Size text and a numeric category id.
	h2, _ := st.Get(ctx, 5002)
	if h2.Release.SizeBytes != 803618161 || h2.Release.CategoryID == nil || *h2.Release.CategoryID != 30 || h2.Release.CategoryName != "Soaps" {
		t.Errorf("release 5002: %+v", h2.Release)
	}
	// An unknown category name is kept as text with no id.
	h3, _ := st.Get(ctx, 5003)
	if h3.Release.CategoryName != "Documentaries" || h3.Release.CategoryID != nil {
		t.Errorf("release 5003 category: %q %v", h3.Release.CategoryName, h3.Release.CategoryID)
	}
	if h8, _ := st.Get(ctx, 5008); h8.Release.Uploader != nil || h8.Release.Snapshot != nil {
		t.Errorf("release 5008 should have no uploader or snapshot: %+v", h8.Release)
	}
	if h.Keys.NameFold != " harbour lights " || h.Keys.Version != normalise.Version {
		t.Errorf("keys not derived: %+v", h.Keys)
	}
}

func TestImportInfoURL(t *testing.T) {
	const canonical = "https://tracker.example.invalid/torrents/1"
	const sameSite = canonical + "#details"
	for _, tt := range []struct{ name, link, want string }{
		{"other host", "https://other.example.invalid/torrents/1", canonical},
		{"other scheme", "javascript:", canonical},
		{"site link", sameSite, sameSite},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			st := openStore(t)
			path := filepath.Join(t.TempDir(), "links.csv")
			body := "torrent_id,title,published_at,type,size_bytes,info_url\n1,Evening Bulletin,2026-11-29T20:00:00Z,SD,1024," + tt.link + "\n"
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := New(st, keysFunc(t, nil), testSite).Import(ctx, path, Options{}); err != nil {
				t.Fatal(err)
			}
			hit, err := st.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			if got := hit.Release.InfoURL; got != tt.want {
				t.Errorf("imported info link = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStopAfterBatchTwoResumesAtBatchThree(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	path := copyTestdata(t, "sample.jsonl")
	var calls int
	im := New(st, keysFunc(t, &calls), testSite)
	stop := errors.New("stop")
	im.afterBatch = func(batch int) error {
		if batch == 2 {
			return stop
		}
		return nil
	}
	_, err := im.Import(ctx, path, Options{BatchSize: 3})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want the stop", err)
	}
	if n, _ := st.Count(ctx); n != 5 {
		t.Fatalf("after two batches the store holds %d releases, want 5 (lines 1-6 hold 5001-5003, 5005, 5006)", n)
	}

	calls = 0
	im.afterBatch = nil
	res, err := im.Import(ctx, path, Options{BatchSize: 3})
	if err != nil {
		t.Fatal(err)
	}
	if res.ResumedFrom != 6 {
		t.Errorf("ResumedFrom = %d, want 6", res.ResumedFrom)
	}
	// Lines 7-10 hold one bad row and three good ones; resuming must not re-derive keys for lines 1-6.
	if calls != 3 {
		t.Errorf("keys derived %d times after resume, want 3", calls)
	}
	if res.New != 8 || res.Rejected != 2 || res.Duplicate != 0 {
		t.Errorf("cumulative counts after resume: %+v", res)
	}
	if n, _ := st.Count(ctx); n != 8 {
		t.Errorf("store holds %d releases, want 8", n)
	}
	rej := readRejects(t, path+".rejects.jsonl")
	if len(rej) != 2 || rej[0].Line != 4 || rej[1].Line != 7 {
		t.Errorf("rejects after resume: %+v", rej)
	}
}

func TestResumeDropsRejectsPastTheCommittedCheckpoint(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	path := copyTestdata(t, "sample.jsonl")
	im := New(st, keysFunc(t, nil), testSite)
	stop := errors.New("stop")
	im.afterBatch = func(batch int) error {
		if batch == 2 {
			return stop
		}
		return nil
	}
	if _, err := im.Import(ctx, path, Options{BatchSize: 3}); !errors.Is(err, stop) {
		t.Fatalf("err = %v, want the stop", err)
	}
	// A crash after the rejects were appended but before the checkpoint committed leaves lines past it.
	if err := appendRejects(path+".rejects.jsonl", []reject{{Line: 7, Reason: "title: required"}}); err != nil {
		t.Fatal(err)
	}
	im.afterBatch = nil
	res, err := im.Import(ctx, path, Options{BatchSize: 3})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 8 || res.Rejected != 2 || res.Duplicate != 0 {
		t.Errorf("cumulative counts after resume: %+v", res)
	}
	rej := readRejects(t, path+".rejects.jsonl")
	if len(rej) != 2 || rej[0].Line != 4 || rej[1].Line != 7 {
		t.Errorf("rejects after resume: %+v", rej)
	}
}

func TestBadRowsAreRejectedWithTheirLine(t *testing.T) {
	ctx := context.Background()
	for name, lines := range map[string][2]int{"sample.jsonl": {4, 7}, "sample.csv": {5, 8}} {
		t.Run(name, func(t *testing.T) {
			path := copyTestdata(t, name)
			res, err := New(openStore(t), keysFunc(t, nil), testSite).Import(ctx, path, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if res.RejectsPath != path+".rejects.jsonl" {
				t.Errorf("RejectsPath = %q", res.RejectsPath)
			}
			rej := readRejects(t, res.RejectsPath)
			if len(rej) != 2 || rej[0].Line != lines[0] || rej[1].Line != lines[1] {
				t.Fatalf("rejects: %+v, want lines %v", rej, lines)
			}
			if !strings.Contains(rej[0].Reason, "published_at") || !strings.Contains(rej[1].Reason, "title") {
				t.Errorf("reasons: %q, %q", rej[0].Reason, rej[1].Reason)
			}
		})
	}
}

func TestRejectsFileRestartsWhenRunStartsAtLineZero(t *testing.T) {
	ctx := context.Background()
	path := copyTestdata(t, "sample.jsonl")
	im := New(openStore(t), keysFunc(t, nil), testSite)
	for range 2 {
		if _, err := im.Import(ctx, path, Options{}); err != nil {
			t.Fatal(err)
		}
	}
	if rej := readRejects(t, path+".rejects.jsonl"); len(rej) != 2 {
		t.Errorf("rejects file holds %d rows after two full runs, want 2", len(rej))
	}
}

func TestImportedRowNeverOverwritesFeedRow(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	feed := model.Release{TorrentID: 5001, RawTitle: "Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs] *Note*", Type: "HD1080p", SizeBytes: 42, PublishedAt: now,
		Source: "feed:main", FirstSeenAt: now, LastSeenAt: now, SeenCount: 1}
	if _, err := st.UpsertFeedItems(ctx, []model.Release{feed}, keysFunc(t, nil)); err != nil {
		t.Fatal(err)
	}
	res, err := New(st, keysFunc(t, nil), testSite).Import(ctx, copyTestdata(t, "sample.jsonl"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 7 || res.Duplicate != 1 || res.Filled != 1 {
		t.Errorf("counts: %+v", res)
	}
	h, _ := st.Get(ctx, 5001)
	if h.Release.RawTitle != feed.RawTitle || h.Release.SizeBytes != 42 || h.Release.Source != "feed:main" {
		t.Errorf("feed row changed: %+v", h.Release)
	}
	if h.Release.TVDBID == nil || *h.Release.TVDBID != 1001 || h.Release.Snapshot == nil {
		t.Errorf("null fields were not filled: %v %v", h.Release.TVDBID, h.Release.Snapshot)
	}
}

func TestRowValidation(t *testing.T) {
	ctx := context.Background()
	good := `{"torrent_id":1,"title":"Harbour Lights S12E34 [1080p]","published_at":"2026-11-29T20:00:00Z","type":"HD1080p","size_bytes":1000}`
	tests := []struct {
		name, line, reason string // reason "" means accepted
	}{
		{"good", good, ""},
		{"not json", "{nope", "json"},
		{"not an object", "[1,2]", "json"},
		{"missing id", `{"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1}`, "torrent_id"},
		{"zero id", `{"torrent_id":0,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1}`, "torrent_id"},
		{"id as text", `{"torrent_id":"7","title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1}`, ""},
		{"missing type", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","size_bytes":1}`, "type"},
		{"missing size", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD"}`, "size"},
		{"zero size", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":0}`, "size"},
		{"bad size text", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size":"lots"}`, "size"},
		{"negative size", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":-5}`, "size"},
		{"bad infohash", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"infohash":"abc"}`, "infohash"},
		{"bad tvdb", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tvdb_id":"abc"}`, "tvdb_id"},
		{"counts without observed_at", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"seeders":3}`, "observed_at"},
		{"negative seeders", `{"torrent_id":2,"title":"x","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"seeders":-1,"observed_at":"2026-11-30T09:00:00Z"}`, "seeders"},
		{"unknown bool, array and object fields", `{"torrent_id":3,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"freeleech":true,"tags":["a","b"],"extra":{"k":1}}`, ""},
		{"bool on non-internal field rejected", `{"torrent_id":2,"title":true,"published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1}`, "title"},
		{"object as value", `{"torrent_id":2,"title":{"a":1},"published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1}`, "title"},
		{"internal json bool true", `{"torrent_id":20,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":true}`, ""},
		{"internal json bool false", `{"torrent_id":21,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":false}`, ""},
		{"internal json string true", `{"torrent_id":22,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":"true"}`, ""},
		{"internal json string false", `{"torrent_id":23,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":"false"}`, ""},
		{"internal json null", `{"torrent_id":24,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":null}`, ""},
		{"internal json empty string", `{"torrent_id":25,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":""}`, ""},
		{"internal number 1 rejected", `{"torrent_id":26,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":1}`, "internal"},
		{"internal number 0 rejected", `{"torrent_id":27,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":0}`, "internal"},
		{"internal string 1 rejected", `{"torrent_id":28,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":"1"}`, "internal"},
		{"internal string yes rejected", `{"torrent_id":29,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":"yes"}`, "internal"},
		{"internal string t rejected", `{"torrent_id":30,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":"t"}`, "internal"},
		{"internal array rejected", `{"torrent_id":31,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":[true]}`, "internal"},
		{"internal object rejected", `{"torrent_id":32,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"internal":{"v":true}}`, "internal"},
		{"tmdb tv", `{"torrent_id":10,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":555,"tmdb_kind":"tv"}`, ""},
		{"tmdb tv uppercase kind and string id", `{"torrent_id":11,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":"555","tmdb_kind":"TV"}`, ""},
		{"tmdb movie accepted", `{"torrent_id":12,"title":"x (2020)","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":555,"tmdb_kind":"movie"}`, ""},
		{"tmdb without kind accepted", `{"torrent_id":13,"title":"x (2020)","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":555}`, ""},
		{"tmdb_id zero", `{"torrent_id":14,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":0,"tmdb_kind":"tv"}`, "tmdb_id"},
		{"tmdb_id negative", `{"torrent_id":15,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":-3,"tmdb_kind":"movie"}`, "tmdb_id"},
		{"tmdb_id non-integer", `{"torrent_id":16,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":"abc","tmdb_kind":"tv"}`, "tmdb_id"},
		{"tmdb_kind invalid", `{"torrent_id":17,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":555,"tmdb_kind":"anime"}`, "tmdb_kind"},
		{"tmdb_kind number", `{"torrent_id":18,"title":"x S01E01","published_at":"2026-11-29T20:00:00Z","type":"SD","size_bytes":1,"tmdb_id":555,"tmdb_kind":1}`, "tmdb_kind"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "one.jsonl")
			if err := os.WriteFile(path, []byte(tt.line+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			res, err := New(openStore(t), keysFunc(t, nil), testSite).Import(ctx, path, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if tt.reason == "" {
				if res.New != 1 || res.Rejected != 0 {
					t.Fatalf("not accepted: %+v", res)
				}
				return
			}
			if res.Rejected != 1 || res.New != 0 {
				t.Fatalf("not rejected: %+v", res)
			}
			rej := readRejects(t, res.RejectsPath)
			if len(rej) != 1 || rej[0].Line != 1 || !strings.Contains(rej[0].Reason, tt.reason) {
				t.Errorf("rejects %+v, want a reason naming %q", rej, tt.reason)
			}
		})
	}
}

func TestFormatSelection(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	body, _ := os.ReadFile("testdata/sample.csv")
	noExt := filepath.Join(dir, "backfill")
	if err := os.WriteFile(noExt, body, 0o600); err != nil {
		t.Fatal(err)
	}
	im := New(openStore(t), keysFunc(t, nil), testSite)
	if _, err := im.Import(ctx, noExt, Options{}); err == nil {
		t.Error("a file with no known extension and no --format was accepted")
	}
	if res, err := im.Import(ctx, noExt, Options{Format: "csv"}); err != nil || res.New != 8 {
		t.Errorf("explicit csv: %+v, %v", res, err)
	}
	if _, err := im.Import(ctx, noExt, Options{Format: "xml"}); err == nil {
		t.Error("unknown format accepted")
	}
}

func TestCSVNeedsItsRequiredColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.csv")
	if err := os.WriteFile(path, []byte("torrent_id,title\n1,x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(openStore(t), keysFunc(t, nil), testSite).Import(context.Background(), path, Options{}); err == nil || !strings.Contains(err.Error(), "published_at") {
		t.Errorf("err = %v, want the missing column named", err)
	}
}

func TestExportSince(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	cat := 30
	mk := func(id int64, title string, seen time.Duration, catID *int) model.Release {
		return model.Release{TorrentID: id, RawTitle: title, CategoryID: catID, Type: "SD", SizeBytes: 1, PublishedAt: now.Add(-seen),
			Source: "feed:main", FirstSeenAt: now.Add(-seen), LastSeenAt: now, SeenCount: 1}
	}
	rs := []model.Release{
		mk(1, "Recent One S01E01 [540p]", time.Hour, &cat),
		mk(2, "Recent Two\tWith Tab (Nov 29 2026) [540p]", 20*time.Hour, nil),
		mk(3, "Old One S01E01 [540p]", 48*time.Hour, &cat),
	}
	if _, err := st.UpsertFeedItems(ctx, rs, keysFunc(t, nil)); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	n, err := Export(ctx, st, 24*time.Hour, now, &buf)
	if err != nil || n != 2 {
		t.Fatalf("Export = %d, %v", n, err)
	}
	got := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	want := []string{"Recent One S01E01 [540p]\t30\tSD", "Recent Two With Tab (Nov 29 2026) [540p]\t\tSD"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("export:\n%q\nwant\n%q", got, want)
	}
	if _, err := Export(ctx, st, 0, now, &buf); err == nil {
		t.Error("a zero window was accepted")
	}
}

func TestTMDBImportOnlyStoresTVAndResolvesAgainstStoredCatalogue(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	// Populate the stored catalogue: tmdb 555 -> tvdb 200; name "Harbour Lights" -> tvdb 100.
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	series := []store.Series{
		{TVDBID: 100, TMDBID: 0, Title: "Harbour Lights", SeriesType: "standard", TitlesFold: []string{" harbour lights "}},
		{TVDBID: 200, TMDBID: 555, Title: "Different Show", SeriesType: "standard", TitlesFold: []string{" different show "}},
		{TVDBID: 300, TMDBID: 777, Title: "Ambiguous A", SeriesType: "standard", TitlesFold: []string{" ambiguous a "}},
		{TVDBID: 301, TMDBID: 777, Title: "Ambiguous B", SeriesType: "standard", TitlesFold: []string{" ambiguous b "}},
	}
	if _, err := st.ReplaceCatalogueUmbrellaAndTVDB(ctx, series, nil, now, nil); err != nil {
		t.Fatal(err)
	}

	// Seed an existing feed row (6005) missing tmdb_id.
	feed := model.Release{TorrentID: 6005, RawTitle: "Harbour Lights S01E01 [1080p]", Type: "HD1080p", SizeBytes: 1000, PublishedAt: now,
		Source: "feed:main", FirstSeenAt: now, LastSeenAt: now, SeenCount: 1}
	if _, err := st.UpsertFeedItems(ctx, []model.Release{feed}, keysFunc(t, nil)); err != nil {
		t.Fatal(err)
	}

	csvData := strings.Join([]string{
		"torrent_id,title,published_at,type,size_bytes,tvdb_id,tmdb_id,tmdb_kind",
		"6001,Unrelated Title S01E01 [1080p],2026-11-29T20:00:00Z,HD1080p,1000,,555,tv",
		"6002,Harbour Lights S01E02 [1080p],2026-11-29T20:01:00Z,HD1080p,1000,999,555,tv",
		"6003,Unrelated Film (2020),2026-11-29T20:02:00Z,HD1080p,1000,,555,movie",
		"6004,Unrelated Special (2020),2026-11-29T20:03:00Z,HD1080p,1000,,555,",
		"6005,Harbour Lights S01E01 [1080p],2026-11-29T20:04:00Z,HD1080p,1000,,555,tv",
		"6006,Harbour Lights S01E03 [1080p],2026-11-29T20:05:00Z,HD1080p,1000,,777,tv",
	}, "\n") + "\n"
	path := filepath.Join(t.TempDir(), "tmdb.csv")
	if err := os.WriteFile(path, []byte(csvData), 0o600); err != nil {
		t.Fatal(err)
	}

	im := New(st, keysFunc(t, nil), testSite)
	res, err := im.Import(ctx, path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 5 || res.Duplicate != 1 || res.Filled != 1 || res.Rejected != 0 {
		t.Fatalf("first import: %+v", res)
	}

	// Second identical import changes nothing.
	res2, err := im.Import(ctx, path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res2.New != 0 || res2.Duplicate != 6 || res2.Filled != 0 || res2.Rejected != 0 {
		t.Fatalf("second import: %+v", res2)
	}

	check := func(id int64, wantTMDB, wantTVDB int64, wantSrc string) {
		t.Helper()
		h, err := st.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var gotTMDB, gotTVDB int64
		if h.Release.TMDBID != nil {
			gotTMDB = *h.Release.TMDBID
		}
		if h.Release.TVDBID != nil {
			gotTVDB = *h.Release.TVDBID
		}
		if gotTMDB != wantTMDB || gotTVDB != wantTVDB || h.Release.TVDBSource != wantSrc {
			t.Errorf("release %d: got tmdb=%d tvdb=%d (%q), want tmdb=%d tvdb=%d (%q)",
				id, gotTMDB, gotTVDB, h.Release.TVDBSource, wantTMDB, wantTVDB, wantSrc)
		}
	}
	check(6001, 555, 200, model.TVDBSourceCatalogue) // TMDB match without name match
	check(6002, 555, 999, model.TVDBSourceImport)    // import TVDB takes precedence over TMDB
	check(6003, 0, 0, "")                            // movie kind never stores TMDB id or sets TVDB id
	check(6004, 0, 0, "")                            // empty kind never stores TMDB id or sets TVDB id
	check(6005, 555, 200, model.TVDBSourceCatalogue) // existing feed row got TMDB filled and resolved
	check(6006, 777, 100, model.TVDBSourceCatalogue) // ambiguous TMDB fell back to name match
}

func TestDuplicateTorrentIDInSameBatchKeepsFirstKeys(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	series := []store.Series{
		{TVDBID: 100, Title: "Example Show", SeriesType: "standard", TitlesFold: []string{" example show "}},
	}
	if _, err := st.ReplaceCatalogueUmbrellaAndTVDB(ctx, series, nil, now, nil); err != nil {
		t.Fatal(err)
	}

	jsonl := strings.Join([]string{
		// Both rows omit tvdb_id so both run through matcher.Annotate.
		`{"torrent_id":7001,"title":"Example Show S01E01 [1080p]","published_at":"2026-11-29T20:00:00Z","type":"HD1080p","size_bytes":1000}`,
		`{"torrent_id":7001,"title":"Example Show S01E02 [1080p]","published_at":"2026-11-29T20:01:00Z","type":"HD1080p","size_bytes":1000}`,
		// First row carries tvdb_id (skips matcher); second row omits tvdb_id.
		`{"torrent_id":7002,"title":"Example Show S02E01 [1080p]","published_at":"2026-11-29T20:02:00Z","type":"HD1080p","size_bytes":1000,"tvdb_id":999}`,
		`{"torrent_id":7002,"title":"Example Show S02E05 [1080p]","published_at":"2026-11-29T20:03:00Z","type":"HD1080p","size_bytes":1000}`,
	}, "\n") + "\n"
	path := filepath.Join(t.TempDir(), "dup.jsonl")
	if err := os.WriteFile(path, []byte(jsonl), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := New(st, keysFunc(t, nil), testSite).Import(ctx, path, Options{BatchSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 2 || res.Duplicate != 2 || res.Rejected != 0 {
		t.Fatalf("import result: %+v", res)
	}

	h1, err := st.Get(ctx, 7001)
	if err != nil {
		t.Fatal(err)
	}
	if h1.Release.RawTitle != "Example Show S01E01 [1080p]" ||
		h1.Keys.Season == nil || *h1.Keys.Season != 1 ||
		h1.Keys.EpisodeFrom == nil || *h1.Keys.EpisodeFrom != 1 {
		t.Fatalf("7001 stored title/keys mismatch: title=%q season=%v ep=%v", h1.Release.RawTitle, h1.Keys.Season, h1.Keys.EpisodeFrom)
	}

	h2, err := st.Get(ctx, 7002)
	if err != nil {
		t.Fatal(err)
	}
	if h2.Release.RawTitle != "Example Show S02E01 [1080p]" ||
		h2.Keys.Season == nil || *h2.Keys.Season != 2 ||
		h2.Keys.EpisodeFrom == nil || *h2.Keys.EpisodeFrom != 1 {
		t.Fatalf("7002 stored title/keys mismatch: title=%q season=%v ep=%v", h2.Release.RawTitle, h2.Keys.Season, h2.Keys.EpisodeFrom)
	}

	// Search by episode must find S01E01 and not S01E02.
	s1, ep1, ep2 := 1, 1, 2
	hits1, err := st.Search(ctx, store.SearchQuery{Tokens: []string{"example", "show"}, Season: &s1, Episode: &ep1})
	if err != nil || len(hits1) != 1 || hits1[0].Release.TorrentID != 7001 {
		t.Fatalf("search S01E01 = %d hits, err=%v", len(hits1), err)
	}
	hits2, err := st.Search(ctx, store.SearchQuery{Tokens: []string{"example", "show"}, Season: &s1, Episode: &ep2})
	if err != nil || len(hits2) != 0 {
		t.Fatalf("search S01E02 = %d hits, err=%v (want 0)", len(hits2), err)
	}
}

func TestInternalFlagImportCSVAndJSONL(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	assertInternal := func(t *testing.T, st *store.Store, id int64, want *bool) {
		t.Helper()
		h, err := st.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if (h.Release.Internal == nil) != (want == nil) || (want != nil && *h.Release.Internal != *want) {
			t.Fatalf("release %d: internal=%v, want %v", id, h.Release.Internal, want)
		}
	}

	t.Run("csv values, rejects, idempotency and feed preservation", func(t *testing.T) {
		st := openStore(t)
		feed := model.Release{TorrentID: 7004, RawTitle: "Harbour Lights S01E04 [1080p]", Type: "HD1080p", SizeBytes: 1000, PublishedAt: now,
			Source: "feed:main", FirstSeenAt: now, LastSeenAt: now, SeenCount: 1}
		if _, err := st.UpsertFeedItems(ctx, []model.Release{feed}, keysFunc(t, nil)); err != nil {
			t.Fatal(err)
		}

		csvData := strings.Join([]string{
			"torrent_id,title,published_at,type,size_bytes,internal",
			"7001,Harbour Lights S01E01 [1080p],2026-11-29T20:00:00Z,HD1080p,1000,true",
			"7002,Harbour Lights S01E02 [1080p],2026-11-29T20:01:00Z,HD1080p,1000,false",
			"7003,Harbour Lights S01E03 [1080p],2026-11-29T20:02:00Z,HD1080p,1000,",
			"7004,Harbour Lights S01E04 [1080p],2026-11-29T20:03:00Z,HD1080p,1000,TRUE",
			"7005,Harbour Lights S01E05 [1080p],2026-11-29T20:04:00Z,HD1080p,1000,FALSE",
			"7006,Harbour Lights S01E06 [1080p],2026-11-29T20:05:00Z,HD1080p,1000,1",
			"7007,Harbour Lights S01E07 [1080p],2026-11-29T20:06:00Z,HD1080p,1000,yes",
			"7008,Harbour Lights S01E08 [1080p],2026-11-29T20:07:00Z,HD1080p,1000,0",
			"7009,Harbour Lights S01E09 [1080p],2026-11-29T20:08:00Z,HD1080p,1000,maybe",
		}, "\n") + "\n"
		path := filepath.Join(t.TempDir(), "internal.csv")
		if err := os.WriteFile(path, []byte(csvData), 0o600); err != nil {
			t.Fatal(err)
		}

		im := New(st, keysFunc(t, nil), testSite)
		res, err := im.Import(ctx, path, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.New != 4 || res.Duplicate != 1 || res.Filled != 1 || res.Rejected != 4 {
			t.Fatalf("first import: %+v", res)
		}
		rej := readRejects(t, res.RejectsPath)
		if len(rej) != 4 {
			t.Fatalf("rejects: %+v", rej)
		}
		for i, wantLine := range []int{7, 8, 9, 10} {
			if rej[i].Line != wantLine || !strings.Contains(rej[i].Reason, "internal") {
				t.Errorf("reject[%d] = %+v, want line %d naming internal", i, rej[i], wantLine)
			}
		}

		yes, no := true, false
		assertInternal(t, st, 7001, &yes)
		assertInternal(t, st, 7002, &no)
		assertInternal(t, st, 7003, nil)
		assertInternal(t, st, 7004, &yes)
		assertInternal(t, st, 7005, &no)

		// Second identical import changes nothing.
		res2, err := im.Import(ctx, path, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res2.New != 0 || res2.Duplicate != 5 || res2.Filled != 0 || res2.Rejected != 4 {
			t.Fatalf("second import: %+v", res2)
		}

		// Later feed poll keeps the filled internal flag on 7004 and imported 7001.
		feed7001 := model.Release{TorrentID: 7001, RawTitle: "Harbour Lights S01E01 [1080p]", Type: "HD1080p", SizeBytes: 1000, PublishedAt: now,
			Source: "feed:main", FirstSeenAt: now, LastSeenAt: now.Add(time.Hour), SeenCount: 1}
		feed7004 := feed
		feed7004.LastSeenAt = now.Add(time.Hour)
		if _, err := st.UpsertFeedItems(ctx, []model.Release{feed7001, feed7004}, keysFunc(t, nil)); err != nil {
			t.Fatal(err)
		}
		assertInternal(t, st, 7001, &yes)
		assertInternal(t, st, 7004, &yes)
	})

	t.Run("jsonl values and idempotency", func(t *testing.T) {
		st := openStore(t)
		jsonlData := strings.Join([]string{
			`{"torrent_id":8001,"title":"Harbour Lights S01E01 [1080p]","published_at":"2026-11-29T20:00:00Z","type":"HD1080p","size_bytes":1000,"internal":true}`,
			`{"torrent_id":8002,"title":"Harbour Lights S01E02 [1080p]","published_at":"2026-11-29T20:01:00Z","type":"HD1080p","size_bytes":1000,"internal":false}`,
			`{"torrent_id":8003,"title":"Harbour Lights S01E03 [1080p]","published_at":"2026-11-29T20:02:00Z","type":"HD1080p","size_bytes":1000}`,
		}, "\n") + "\n"
		path := filepath.Join(t.TempDir(), "internal.jsonl")
		if err := os.WriteFile(path, []byte(jsonlData), 0o600); err != nil {
			t.Fatal(err)
		}
		im := New(st, keysFunc(t, nil), testSite)
		res, err := im.Import(ctx, path, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.New != 3 || res.Duplicate != 0 || res.Rejected != 0 {
			t.Fatalf("first import: %+v", res)
		}
		yes, no := true, false
		assertInternal(t, st, 8001, &yes)
		assertInternal(t, st, 8002, &no)
		assertInternal(t, st, 8003, nil)

		res2, err := im.Import(ctx, path, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res2.New != 0 || res2.Duplicate != 3 || res2.Filled != 0 || res2.Rejected != 0 {
			t.Fatalf("second import: %+v", res2)
		}
	})
}
