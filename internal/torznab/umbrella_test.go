package torznab_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
	"github.com/rknightion/rss2torznab/internal/torznab"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

// realRenderer renders with the real normaliser, as the service does.
type realRenderer struct{ prof normalise.Profile }

func (r realRenderer) Render(rel model.Release, _ model.Keys, form model.FormSet, name string) (string, bool) {
	p := normalise.Parse(rel, r.prof)
	if !p.OK {
		return "", false
	}
	return normalise.Render(p, form, name)
}

func (r realRenderer) RenderEpisode(rel model.Release, _ model.Keys, name string, season, episode int) (string, bool) {
	return normalise.RenderEpisode(normalise.Parse(rel, r.prof), name, season, episode)
}

// fakeSonarrAPI serves a series list holding one umbrella series with a scene alias, and its episodes.
func fakeSonarrAPI(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "SONARRPLACEHOLDER" {
			http.Error(w, "unauthorised", http.StatusUnauthorized)
			return
		}
		var body any
		switch {
		case r.URL.Path == "/api/v3/series":
			body = []map[string]any{
				{"id": 7, "tvdbId": 123931, "title": "Channel 5 (UK) Documentaries", "seriesType": "standard",
					"alternateTitles": []map[string]any{{"title": "CH5", "sceneSeasonNumber": -1}}},
				{"id": 8, "tvdbId": 1001, "title": "Harbour Lights", "seriesType": "standard"},
			}
		case r.URL.Path == "/api/v3/episode" && r.URL.Query().Get("seriesId") == "7":
			body = []map[string]any{
				{"seriesId": 7, "seasonNumber": 2026, "episodeNumber": 61, "title": "Inside the Night Ferry", "airDate": "2026-11-27"},
				{"seriesId": 7, "seasonNumber": 2026, "episodeNumber": 62, "title": "Raising the Royals: The Nannies Who Changed the Monarchy", "airDate": "2026-11-28"},
			}
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestUmbrellaSonarrQueries replays the three queries Sonarr sent for an umbrella episode (by tvdbid,
// by its scene alias, by its name) against a store holding the release, a daily-dated programme
// named only by its own title.
func TestUmbrellaSonarrQueries(t *testing.T) {
	ctx := context.Background()
	st := searchtest.Open(t)
	prof, err := normalise.ProfileFromConfig(config.Site{ReleaseGroup: "EXAMPLEGRP", DailyCategories: []string{"News"}})
	if err != nil {
		t.Fatal(err)
	}
	pub := time.Date(2026, 11, 28, 23, 10, 0, 0, time.UTC)
	mk := func(id int64, title string) model.Release {
		return model.Release{TorrentID: id, RawTitle: title, CategoryName: "Documentaries", Type: "HD1080p", SizeBytes: 1 << 30,
			PublishedAt: pub.Add(time.Duration(id) * time.Minute), InfoURL: "https://tracker.example.invalid/torrents/1",
			Source: "feed:latest", FirstSeenAt: pub, LastSeenAt: pub, SeenCount: 1}
	}
	keys := func(r model.Release) model.Keys { return normalise.Parse(r, prof).Keys() }
	if _, err := st.UpsertFeedItems(ctx, []model.Release{
		mk(1, "The Nannies Who Shaped the Monarchy (28 Nov 2026) [1080p mp4]"),
		mk(2, "Motorway Patrol Rush Hour (28 Nov 2026) [1080p mp4]"),
	}, keys); err != nil {
		t.Fatal(err)
	}
	cat := catalogue.New(st, fakeSonarrAPI(t).URL, "SONARRPLACEHOLDER").WithUmbrella([]int64{123931})
	if err := cat.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	ft := &fakeFetch{resp: tracker.Response{Status: 200, Class: tracker.ClassOK, Body: valid}}
	h := &harness{st: st, fetch: ft, h: torznab.New(torznab.Config{
		APIKey: apiKey, PublicURL: "http://rss2torznab:8080/", Seeders: 5, Peers: 6, WaitMax: 70 * time.Second,
		HasCatalogue: true, Now: func() time.Time { return now },
	}, torznab.Deps{
		Search:   search.New(st, normalise.Fold, realRenderer{prof}, searchtest.Live{M: cat.Matcher}, search.Options{TypeCategories: testTypes}),
		Releases: st, Fetch: ft, Source: fakeSource{},
	}).Handler()}

	const want = "Channel.5.UK.Documentaries.S2026E62.1080p.HDTV.h264-EXAMPLEGRP"
	for _, q := range []string{
		"t=tvsearch&cat=5000,5030,5040&tvdbid=123931&season=2026&ep=62",
		"t=tvsearch&cat=5000,5030,5040&q=CH5&season=2026&ep=62",
		"t=tvsearch&cat=5000,5030,5040&q=" + url.QueryEscape("Channel 5 UK Documentaries") + "&season=2026&ep=62",
	} {
		r := results(t, h.get(api(q)))
		if len(r.Channel.Items) != 1 {
			var got []string
			for _, it := range r.Channel.Items {
				got = append(got, it.Title)
			}
			t.Fatalf("%s: %d items %q, want one %s", q, len(r.Channel.Items), got, want)
		}
		it := r.Channel.Items[0]
		if it.Title != want {
			t.Fatalf("%s: title %q, want %q", q, it.Title, want)
		}
		if got := it.attr(t, "tvdbid"); got != "123931" {
			t.Fatalf("%s: tvdbid %s", q, got)
		}
		if it.GUID != "rss2torznab-1-umbrella-123931-S2026E62" {
			t.Fatalf("%s: guid %s", q, it.GUID)
		}
		if *r.Channel.Response.Total != 1 {
			t.Fatalf("%s: total %d", q, *r.Channel.Response.Total)
		}
		u, err := url.Parse(it.Enclosure.URL)
		if err != nil || u.Query().Get("form") != "umbrella" {
			t.Fatalf("%s: enclosure %s", q, it.Enclosure.URL)
		}
		// The enclosure downloads the same torrent as every other form of the release.
		if rec := h.get(u.RequestURI()); rec.Code != 200 || rec.Body.String() != string(valid) {
			t.Fatalf("%s: download %d %q", q, rec.Code, rec.Body)
		}
	}

	// RSS carries the umbrella item beside the release's own forms, so RSS sync can grab it.
	r := results(t, h.get(api("t=tvsearch")))
	var titles []string
	for _, it := range r.Channel.Items {
		titles = append(titles, it.Title)
	}
	joined := strings.Join(titles, " ")
	if !strings.Contains(joined, want) || !strings.Contains(joined, "Nannies.Who.Shaped.the.Monarchy.2026.11.28") || len(titles) != 5 {
		t.Fatalf("rss items %q", titles)
	}
	if *r.Channel.Response.Total != 5 {
		t.Fatalf("rss total %d", *r.Channel.Response.Total)
	}
}
