package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/search/searchtest"
	"github.com/rknightion/rss2torznab/internal/store"
)

const (
	apiKey = "PLACEHOLDERKEY-PLACEHOLDERKEY-0001"
	rssKey = "PLACEHOLDERKEY-RSS"
)

const yaml = `
public_url: http://user:PLACEHOLDERPASS` + "@" + `cache.example.invalid:8080/base?token=PLACEHOLDERTOKEN
api_key: ` + apiKey + `
site:
  base_url: https://tracker.example.invalid
  rss_key: ` + rssKey + `
  release_group: GRP
  categories:
    - {id: 11, name: Drama}
  exclude_categories: [9]
  types:
    - {name: HD1080p, category: 5040}
feeds:
  - {name: latest, id: 1}
  - {name: second, id: 2}
sonarr:
  url: http://sonarr.example.invalid:8989
  api_key: PLACEHOLDERKEY-SONARR
otlp:
  endpoint: https://otlp.example.invalid/otlp
  instance_id: PLACEHOLDERINSTANCE
  token: PLACEHOLDERKEY-OTLP
`

var now = searchtest.Base.Add(24 * time.Hour)

type env struct {
	*httptest.Server
	store     *store.Store
	catalogue *catalogue.Catalogue
	gate      ratelimit.GateState
	torrents  []int64
	cookie    *http.Cookie
}

func setup(t *testing.T, umbrella ...int64) *env {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml), func(string) (string, bool) { return "", false }, "test")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	prof, err := normalise.ProfileFromConfig(cfg.Site)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{store: searchtest.Open(t)}
	var searchCatalogue search.Catalogue
	if len(umbrella) > 0 {
		e.catalogue = catalogue.New(e.store, cfg.Sonarr.URL, cfg.Sonarr.APIKey).WithUmbrella(umbrella)
		searchCatalogue = searchtest.Live{M: e.catalogue.Matcher}
	}
	srch := search.New(e.store, searchtest.Fold, searchtest.Renderer{}, searchCatalogue, search.Options{TypeCategories: map[string]int{"HD1080p": 5040}})
	s := New(Config{App: cfg, Profile: prof, Version: "test", Now: func() time.Time { return now },
		Assets: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>app")}, "theme.js": {Data: []byte("1")}, "assets/a.js": {Data: []byte("1")}},
	}, Deps{Store: e.store, Catalogue: e.catalogue, Search: srch, Gate: func() ratelimit.GateState { return e.gate },
		Torrent: func(w http.ResponseWriter, _ *http.Request, id int64) {
			e.torrents = append(e.torrents, id)
			_, _ = w.Write([]byte("d8:announce3:urle"))
		}})
	e.Server = httptest.NewServer(s.Handler())
	t.Cleanup(e.Close)
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "backups"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"rss2torznab-20261128.db", "rss2torznab-20261129.db", "rss2torznab-20261130.db.tmp"} {
		if err := os.WriteFile(filepath.Join(cfg.DataDir, "backups", n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e *env) do(t *testing.T, method, path, body string, edit ...func(*http.Request)) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, e.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if e.cookie != nil {
		req.AddCookie(e.cookie)
	}
	for _, f := range edit {
		f(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func (e *env) signIn(t *testing.T) {
	t.Helper()
	res, body := e.do(t, "POST", "/ui/api/login", `{"api_key":"`+apiKey+`"}`)
	if res.StatusCode != 200 || len(res.Cookies()) != 1 {
		t.Fatalf("sign-in: %d %s", res.StatusCode, body)
	}
	e.cookie = res.Cookies()[0]
}

func (e *env) get(t *testing.T, path string, into any) {
	t.Helper()
	res, body := e.do(t, "GET", path, "")
	if res.StatusCode != 200 {
		t.Fatalf("%s: %d %s", path, res.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func TestEveryPrivateRouteNeedsASession(t *testing.T) {
	e := setup(t)
	routes := (&Server{}).private()
	if len(routes) < 8 {
		t.Fatalf("only %d private routes", len(routes))
	}
	forged := &http.Cookie{Name: cookieName, Value: "99999999999.AAAA"}
	for _, c := range []*http.Cookie{nil, forged} {
		e.cookie = c
		for p := range routes {
			method, path, _ := strings.Cut(p, " ")
			res, body := e.do(t, method, strings.ReplaceAll(path, "{id}", "1"), "")
			if res.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s without a session: %d %s", p, res.StatusCode, body)
			}
		}
	}
	if len(e.torrents) != 0 {
		t.Fatalf("torrents were served without a session: %v", e.torrents)
	}
}

func TestSignInAndOut(t *testing.T) {
	e := setup(t)
	for _, body := range []string{
		`{"api_key":""}`,
		`{"api_key":"wrong"}`,
		`{"api_key":"` + strings.Repeat("X", len(apiKey)) + `"}`,
		`{"api_key":"` + apiKey + `extra"}`,
		`{}`,
	} {
		res, _ := e.do(t, "POST", "/ui/api/login", body)
		if res.StatusCode != http.StatusUnauthorized || len(res.Cookies()) != 0 {
			t.Fatalf("%s: %d, cookies %v", body, res.StatusCode, res.Cookies())
		}
	}
	if res, _ := e.do(t, "POST", "/ui/api/login", strings.Repeat("x", 5000)); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized body: %d", res.StatusCode)
	}
	e.signIn(t)
	c := e.cookie
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Secure || strings.Contains(c.Value, apiKey) {
		t.Fatalf("cookie %+v", c)
	}
	var s struct {
		SignedIn bool `json:"signed_in"`
	}
	if e.get(t, "/ui/api/session", &s); !s.SignedIn {
		t.Fatal("not signed in after signing in")
	}
	res, _ := e.do(t, "POST", "/ui/api/logout", "")
	if cs := res.Cookies(); len(cs) != 1 || cs[0].MaxAge >= 0 {
		t.Fatalf("sign-out cookies %+v", cs)
	}
	res, _ = e.do(t, "POST", "/ui/api/login", `{"api_key":"`+apiKey+`"}`, func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") })
	if cs := res.Cookies(); len(cs) != 1 || !cs[0].Secure {
		t.Fatalf("behind https the cookie is %+v, want Secure", cs)
	}
}

func TestSessionTokens(t *testing.T) {
	at := now
	s := newSessions(apiKey, func() time.Time { return at })
	tok, _ := s.issue()
	if !s.valid(tok) {
		t.Fatal("a fresh token is refused")
	}
	if newSessions(apiKey+"x", s.now).valid(tok) {
		t.Fatal("a token outlived a change of API key")
	}
	_, sig, _ := strings.Cut(tok, ".")
	for _, bad := range []string{"", ".", "9999999999." + sig, tok + "A", strings.TrimSuffix(tok, sig)} {
		if s.valid(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	at = now.Add(sessionLife)
	if s.valid(tok) {
		t.Fatal("an expired token is accepted")
	}
}

func TestOtherSitesCannotWrite(t *testing.T) {
	e := setup(t)
	e.signIn(t)
	for _, p := range []string{"/ui/api/releases/1/torrent", "/ui/api/login", "/ui/api/logout"} {
		res, _ := e.do(t, "POST", p, "{}", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s from another site: %d", p, res.StatusCode)
		}
	}
	if len(e.torrents) != 0 {
		t.Fatal("another site caused a download")
	}
	// A link or image on another page is a GET, which must never reach the tracker.
	if res, _ := e.do(t, "GET", "/ui/api/releases/1/torrent", ""); res.StatusCode != http.StatusMethodNotAllowed || len(e.torrents) != 0 {
		t.Fatalf("GET torrent: %d", res.StatusCode)
	}
}

func TestNoRouteShowsASecret(t *testing.T) {
	e := setup(t)
	searchtest.Seed(t, e.store, searchtest.Spec{ID: 1, Name: "alpha", Forms: model.FormStandard})
	e.signIn(t)
	for p := range (&Server{}).private() {
		method, path, _ := strings.Cut(p, " ")
		path = strings.ReplaceAll(path, "{id}", "1")
		if path == "/ui/api/search" {
			path += "?t=search"
		}
		res, body := e.do(t, method, path, "")
		if res.StatusCode != 200 {
			t.Errorf("%s: %d %s", p, res.StatusCode, body)
		}
		for _, secret := range []string{apiKey, rssKey, "PLACEHOLDERPASS", "PLACEHOLDERTOKEN", "PLACEHOLDERKEY-SONARR", "PLACEHOLDERKEY-OTLP", "PLACEHOLDERINSTANCE"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s shows %s", p, secret)
			}
		}
	}
	var s struct{ Groups []settingGroup }
	e.get(t, "/ui/api/settings", &s)
	values := map[string]string{}
	for _, g := range s.Groups {
		for _, x := range g.Settings {
			values[x.Key] = x.Value
		}
	}
	for k, want := range map[string]string{"site.rss_key": "set", "public_url": "http://cache.example.invalid:8080/base", "site.min_gap": "10s"} {
		if values[k] != want {
			t.Errorf("%s = %q, want %q", k, values[k], want)
		}
	}
}

func TestStaticFilesAndHeaders(t *testing.T) {
	e := setup(t)
	res, body := e.do(t, "GET", "/", "")
	if res.StatusCode != 200 || !strings.Contains(body, "app") || res.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("index: %d %q %v", res.StatusCode, body, res.Header)
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe-") {
		t.Fatalf("csp %q", csp)
	}
	if res, _ := e.do(t, "GET", "/assets/a.js", ""); res.StatusCode != 200 || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %v", res.StatusCode, res.Header)
	}
	for _, p := range []string{"/nope", "/index.html/x", "/ui/api/nope", "/.gitkeep"} {
		if res, _ := e.do(t, "GET", p, ""); res.StatusCode != 404 {
			t.Errorf("%s: %d, want 404", p, res.StatusCode)
		}
	}
}

func TestUnbuiltInterfaceSaysSo(t *testing.T) {
	s := &Server{assets: fstest.MapFS{}}
	w := httptest.NewRecorder()
	s.handleIndex(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "just web-build") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestReleasesListAndDetail(t *testing.T) {
	e := setup(t)
	searchtest.Seed(t, e.store,
		searchtest.Spec{ID: 1, Name: "alpha", Forms: model.FormStandard},
		searchtest.Spec{ID: 2, Name: "beta", Forms: 0},
		searchtest.Spec{ID: 3, Name: "gamma", Forms: model.FormStandard, Type: "Radio"},
		searchtest.Spec{ID: 4, Name: "delta", Forms: model.FormStandard, CatID: searchtest.I(9)},
		searchtest.Spec{ID: 5, Name: "epsilon", Forms: model.FormStandard, Gone: true},
	)
	e.signIn(t)
	var list struct {
		Items []releaseView
		Total int
	}
	e.get(t, "/ui/api/releases", &list)
	got := map[int64]string{}
	for _, r := range list.Items {
		got[r.ID] = r.Verdict.Status
	}
	want := map[int64]string{1: statusOK, 2: statusWarn, 3: statusInfo, 4: statusInfo, 5: statusRetired}
	for id, st := range want {
		if got[id] != st {
			t.Errorf("release %d is %q, want %q", id, got[id], st)
		}
	}
	e.get(t, "/ui/api/releases?state=hidden&page=1", &list)
	if list.Total != 2 {
		t.Errorf("hidden total %d, want 2", list.Total)
	}
	e.get(t, "/ui/api/releases?page=9", &list)
	if len(list.Items) != 0 || list.Total != 5 {
		t.Errorf("past the end: %d items of %d", len(list.Items), list.Total)
	}
	var d struct {
		Release releaseView
		Forms   []formView
		InfoURL string `json:"info_url"`
	}
	e.get(t, "/ui/api/releases/1", &d)
	if d.Release.ID != 1 || d.InfoURL != "https://tracker.example.invalid/torrents/1" {
		t.Errorf("detail %+v", d)
	}
	for path, code := range map[string]int{
		"/ui/api/releases/77": 404, "/ui/api/releases/x": 404, "/ui/api/releases/-1": 404,
		"/ui/api/releases?state=nope": 400, "/ui/api/releases?tvdb=x": 400, "/ui/api/releases?q=" + strings.Repeat("a", 201): 400,
		"/ui/api/search": 400, "/ui/api/search?t=tvsearch&season=x": 400,
	} {
		if res, body := e.do(t, "GET", path, ""); res.StatusCode != code {
			t.Errorf("%s: %d %s, want %d", path, res.StatusCode, body, code)
		}
	}
}

func TestReleaseDetailUmbrellaNumbers(t *testing.T) {
	const tvdbID = 42
	e := setup(t, tvdbID)
	ctx := context.Background()
	series := []store.Series{{TVDBID: tvdbID, Title: "Field Notes", SeriesType: "standard"}}
	episodes := []store.UmbrellaEpisode{
		{TVDBID: tvdbID, Season: 1, Episode: 2, SceneSeason: 3, SceneEpisode: 4,
			AirDate: model.Date{Year: 2026, Month: 11, Day: 29}, Title: "Glass Gardens"},
		{TVDBID: tvdbID, Season: 5, Episode: 6,
			AirDate: model.Date{Year: 2026, Month: 12, Day: 6}, Title: "Paper Forests"},
	}
	if _, err := e.store.ReplaceCatalogueUmbrellaAndTVDB(ctx, series, episodes, now, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.catalogue.Load(ctx); err != nil {
		t.Fatal(err)
	}
	searchtest.Seed(t, e.store,
		searchtest.Spec{ID: 1, Name: "glass gardens", Air: "2026-11-29", Forms: model.FormDaily},
		searchtest.Spec{ID: 2, Name: "paper forests", Air: "2026-12-06", Forms: model.FormDaily},
	)
	e.signIn(t)

	for _, tc := range []struct {
		name            string
		id              int64
		season, episode int
		title, guid     string
	}{
		{"scene numbers", 1, 3, 4, "Field.Notes.S03E04.1080p.HDTV.h264-GRP", "rss2torznab-1-umbrella-42-S01E02"},
		{"TVDB fallback", 2, 5, 6, "Field.Notes.S05E06.1080p.HDTV.h264-GRP", "rss2torznab-2-umbrella-42-S05E06"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var detail struct {
				Umbrella *struct {
					Season  int `json:"season"`
					Episode int `json:"episode"`
				} `json:"umbrella"`
			}
			e.get(t, fmt.Sprintf("/ui/api/releases/%d", tc.id), &detail)
			if detail.Umbrella == nil {
				t.Fatal("release detail has no umbrella episode")
			}
			if got := detail.Umbrella; got.Season != tc.season || got.Episode != tc.episode {
				t.Errorf("release detail umbrella numbers = S%02dE%02d, want S%02dE%02d", got.Season, got.Episode, tc.season, tc.episode)
			}

			var results struct{ Items []searchItem }
			e.get(t, fmt.Sprintf("/ui/api/search?t=tvsearch&tvdbid=%d&season=%d&ep=%d", tvdbID, tc.season, tc.episode), &results)
			if len(results.Items) != 1 || results.Items[0].ID != tc.id || results.Items[0].Title != tc.title || results.Items[0].GUID != tc.guid {
				t.Errorf("search returned %+v, want release %d with title %q and GUID %q", results.Items, tc.id, tc.title, tc.guid)
			}
		})
	}
}

func TestReleaseInfoURL(t *testing.T) {
	const canonical = "https://tracker.example.invalid/torrents/1"
	const sameSite = canonical + "#details"
	const alternate = "https://tracker.example.invalid/t/1"
	e := setup(t)
	searchtest.Seed(t, e.store, searchtest.Spec{ID: 1, Name: "alpha", Forms: model.FormStandard})
	e.signIn(t)
	ctx := context.Background()
	hit, err := e.store.Get(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, link, want string }{
		{"other host", "https://other.example.invalid/torrents/1", canonical},
		{"other scheme", "javascript:", canonical},
		{"data scheme", "data:,", canonical},
		{"missing link", "", canonical},
		{"relative link", "/x", canonical},
		{"site link", sameSite, sameSite},
		{"alternate site link", alternate, alternate},
	} {
		t.Run(tt.name, func(t *testing.T) {
			release := hit.Release
			release.InfoURL = tt.link
			if _, err := e.store.UpsertFeedItems(ctx, []model.Release{release}, func(model.Release) model.Keys { return hit.Keys }); err != nil {
				t.Fatal(err)
			}
			var detail struct {
				InfoURL string `json:"info_url"`
			}
			e.get(t, "/ui/api/releases/1", &detail)
			if detail.InfoURL != tt.want {
				t.Errorf("API info link = %q, want %q", detail.InfoURL, tt.want)
			}
		})
	}
}

func TestReleaseParseReasonAndMetadata(t *testing.T) {
	e := setup(t)
	searchtest.Seed(t, e.store, searchtest.Spec{ID: 1, Name: "quartz", TMDB: 12345, Internal: new(true)})
	e.signIn(t)

	var detail struct {
		Parsed struct {
			Reason string `json:"reason"`
		} `json:"parsed"`
		TMDBID   *int64 `json:"tmdb_id"`
		Internal *bool  `json:"internal"`
	}
	e.get(t, "/ui/api/releases/1", &detail)
	if detail.Parsed.Reason != "no-marker" {
		t.Errorf("parse reason = %q, want no-marker", detail.Parsed.Reason)
	}
	if detail.TMDBID == nil || *detail.TMDBID != 12345 || detail.Internal == nil || !*detail.Internal {
		t.Errorf("release detail does not show TMDB id 12345 and internal true: %+v", detail)
	}

	var results struct {
		Items []struct {
			ID       int64 `json:"id"`
			Internal *bool `json:"internal"`
		} `json:"items"`
	}
	e.get(t, "/ui/api/search?t=search&q=quartz", &results)
	if len(results.Items) != 1 || results.Items[0].ID != 1 || results.Items[0].Internal == nil || !*results.Items[0].Internal {
		t.Errorf("search does not mark release 1 as internal: %+v", results.Items)
	}
}

func TestSearchReturnsWhatTorznabWould(t *testing.T) {
	e := setup(t)
	searchtest.Seed(t, e.store,
		searchtest.Spec{ID: 1, Name: "alpha", Forms: model.FormStandard, Season: searchtest.I(2), Ep: searchtest.I(3)},
		searchtest.Spec{ID: 2, Name: "alpha", Forms: model.FormStandard, Season: searchtest.I(2), Ep: searchtest.I(4)},
		searchtest.Spec{ID: 3, Name: "alpha", Forms: model.FormStandard, Season: searchtest.I(2), Ep: searchtest.I(3), Type: "Radio"},
	)
	e.signIn(t)
	var res struct {
		Items []searchItem
		Total int
	}
	e.get(t, "/ui/api/search?t=tvsearch&q=alpha&season=2&ep=3", &res)
	if res.Total != 1 || res.Items[0].ID != 1 || res.Items[0].Title != "Alpha.S02E03.1080p.HDTV.h264-GRP" || res.Items[0].Category != 5040 {
		t.Fatalf("%+v", res)
	}
}

func TestReleaseRowsExposeRatioFlags(t *testing.T) {
	e := setup(t)
	searchtest.Seed(t, e.store,
		searchtest.Spec{ID: 1, Name: "quartz", Freeleech: new(true), DoubleUpload: new(false)},
		searchtest.Spec{ID: 2, Name: "quartz", Freeleech: new(false), DoubleUpload: new(true)},
		searchtest.Spec{ID: 3, Name: "quartz"},
	)
	e.signIn(t)
	for _, path := range []string{"/ui/api/releases", "/ui/api/search?t=search&q=quartz"} {
		var rows struct {
			Items []struct {
				ID           int64           `json:"id"`
				Freeleech    json.RawMessage `json:"freeleech"`
				DoubleUpload json.RawMessage `json:"double_upload"`
			} `json:"items"`
		}
		e.get(t, path, &rows)
		got := map[int64][2]string{}
		for _, row := range rows.Items {
			got[row.ID] = [2]string{string(row.Freeleech), string(row.DoubleUpload)}
		}
		for id, want := range map[int64][2]string{1: {"true", "false"}, 2: {"false", "true"}, 3: {"null", "null"}} {
			if got[id] != want {
				t.Errorf("%s release %d: freeleech and double_upload = %q, want %q", path, id, got[id], want)
			}
		}
	}
}

func TestSearchValidationNamesFieldAndFormat(t *testing.T) {
	e := setup(t)
	e.signIn(t)
	for _, tc := range []struct {
		param, field, format string
	}{
		{"tvdbid=x", "TVDB id", "whole number"},
		{"ep=x", "Episode", "MM/DD"},
	} {
		res, body := e.do(t, "GET", "/ui/api/search?t=tvsearch&"+tc.param, "")
		var reply struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &reply); err != nil {
			t.Fatalf("%s: %v", tc.param, err)
		}
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(reply.Error, tc.field) || !strings.Contains(reply.Error, tc.format) {
			t.Errorf("%s: %d %q, want HTTP 400 naming %s and %s", tc.param, res.StatusCode, reply.Error, tc.field, tc.format)
		}
	}
}

func TestDownloadGoesThroughTheProxy(t *testing.T) {
	e := setup(t)
	e.signIn(t)
	res, body := e.do(t, "POST", "/ui/api/releases/42/torrent", "")
	if res.StatusCode != 200 || body == "" || !slices.Equal(e.torrents, []int64{42}) {
		t.Fatalf("%d %q %v", res.StatusCode, body, e.torrents)
	}
	if res, _ := e.do(t, "POST", "/ui/api/releases/0/torrent", ""); res.StatusCode != 404 || len(e.torrents) != 1 {
		t.Fatalf("id 0: %d", res.StatusCode)
	}
}

func TestStatusAndActivity(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if err := e.store.SaveFeedState(ctx, store.FeedState{Feed: "latest", LastStatus: "ok", LastAttemptAt: now.Add(-time.Hour), LastSuccessAt: now.Add(-time.Hour), NextPollAt: now.Add(time.Hour), LastIDs: []int64{1, 2}}); err != nil {
		t.Fatal(err)
	}
	for _, age := range []time.Duration{time.Hour, 48 * time.Hour} {
		if err := e.store.AddGap(ctx, store.Gap{Feed: "latest", FromID: 1, ToID: 9, DetectedAt: now.Add(-age)}); err != nil {
			t.Fatal(err)
		}
	}
	e.signIn(t)
	var s struct {
		Feeds  []feedView
		Gaps   int
		Alerts []alert
	}
	e.get(t, "/ui/api/status", &s)
	if len(s.Feeds) != 2 || s.Feeds[0].Verdict.Status != statusOK || s.Feeds[0].Window != 2 || s.Feeds[1].Verdict.Status != statusQueued {
		t.Fatalf("feeds %+v", s.Feeds)
	}
	if s.Gaps != 2 || len(s.Alerts) != 1 || !strings.HasPrefix(s.Alerts[0].Text, "1 possible gap") {
		t.Fatalf("gaps %d, alerts %+v", s.Gaps, s.Alerts)
	}
	e.gate = ratelimit.GateState{AuthFailed: true, BlockedUntil: now.Add(time.Hour)}
	e.get(t, "/ui/api/status", &s)
	if len(s.Alerts) != 2 || s.Alerts[0].Status != statusFail || s.Feeds[1].Verdict.Status != statusFail {
		t.Fatalf("refused key: %+v", s.Alerts)
	}
	var a struct {
		Backups []backupView
		Gaps    []gapView
	}
	e.get(t, "/ui/api/activity", &a)
	if len(a.Gaps) != 2 || len(a.Backups) != 2 || a.Backups[0].File != "rss2torznab-20261129.db" {
		t.Fatalf("activity %+v", a)
	}
}

func TestFeedVerdict(t *testing.T) {
	old := now.Add(-3 * time.Hour)
	st := func(status string, attempt, next time.Time, failures int) store.FeedState {
		return store.FeedState{LastStatus: status, LastAttemptAt: attempt, NextPollAt: next, Failures: failures}
	}
	for name, tc := range map[string]struct {
		st       store.FeedState
		gate     ratelimit.GateState
		earliest time.Time
		want     string
	}{
		"never polled":                {st("", time.Time{}, time.Time{}, 0), ratelimit.GateState{}, old, statusQueued},
		"good":                        {st("ok", old, now.Add(time.Hour), 0), ratelimit.GateState{}, old, statusOK},
		"a little late":               {st("ok", old, now.Add(-10*time.Minute), 0), ratelimit.GateState{}, old, statusOK},
		"overdue":                     {st("ok", old, now.Add(-time.Hour), 0), ratelimit.GateState{}, old, statusWarn},
		"late only because restarted": {st("ok", old, now.Add(-time.Hour), 0), ratelimit.GateState{}, now.Add(5 * time.Minute), statusOK},
		"polling":                     {st("attempting", now.Add(-time.Minute), now, 0), ratelimit.GateState{}, old, statusRunning},
		"poll cut short":              {st("attempting", old, now, 0), ratelimit.GateState{}, old, statusWarn},
		"failed":                      {st("transient", old, now, 3), ratelimit.GateState{}, old, statusWarn},
		"key refused":                 {st("auth_failed", old, now, 0), ratelimit.GateState{AuthFailed: true}, old, statusFail},
		"new key not tried yet":       {st("auth_failed", old, now, 0), ratelimit.GateState{}, old, statusQueued},
	} {
		if got := feedVerdict(tc.st, tc.gate, tc.earliest, now); got.Status != tc.want {
			t.Errorf("%s: %+v, want %s", name, got, tc.want)
		}
	}
	if v := feedVerdict(st("rate_limited", old, now, 3), ratelimit.GateState{}, old, now); v.Note != "The site asked for fewer requests, 3 times in a row" {
		t.Errorf("note %q", v.Note)
	}
}

func TestIntegrationsOffOutputUnchanged(t *testing.T) {
	e := setup(t)
	e.signIn(t)

	_, statusBody := e.do(t, "GET", "/ui/api/status", "")
	var s struct {
		Catalogue map[string]any `json:"catalogue"`
		Alerts    []alert        `json:"alerts"`
	}
	if err := json.Unmarshal([]byte(statusBody), &s); err != nil {
		t.Fatal(err)
	}
	if s.Catalogue["on"] != false || s.Catalogue["refreshed_at"] != nil {
		t.Fatalf("catalogue = %v", s.Catalogue)
	}
	if _, hasFailedAt := s.Catalogue["failed_at"]; hasFailedAt {
		t.Fatalf("status catalogue unexpectedly contains failed_at: %v", s.Catalogue)
	}
	if len(s.Alerts) != 0 {
		t.Fatalf("alerts = %+v, want empty", s.Alerts)
	}

	_, catBody := e.do(t, "GET", "/ui/api/catalogue", "")
	var c map[string]any
	if err := json.Unmarshal([]byte(catBody), &c); err != nil {
		t.Fatal(err)
	}
	if _, hasFailedAt := c["failed_at"]; hasFailedAt || len(c) != 3 {
		t.Fatalf("catalogue off payload = %s", catBody)
	}
}

func TestSonarrAndQBittorrentFailureAlerts(t *testing.T) {
	cfg, err := config.Parse([]byte(yaml), func(string) (string, bool) { return "", false }, "test")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	prof, err := normalise.ProfileFromConfig(cfg.Site)
	if err != nil {
		t.Fatal(err)
	}

	const upstreamLeak = "https://secret-sonarr.example.invalid/api/v3/series?apikey=PLACEHOLDERKEY-UPSTREAM"
	var failSonarr atomic.Bool
	failSonarr.Store(true)
	sonarrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failSonarr.Load() {
			http.Error(w, "upstream error at "+upstreamLeak, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":1,"title":"Harbour Lights","tvdbId":1001,"seriesType":"standard"}]`))
	}))
	t.Cleanup(sonarrSrv.Close)

	st := searchtest.Open(t)
	cat := catalogue.New(st, sonarrSrv.URL, "PLACEHOLDERKEY-SONARR")
	srch := search.New(st, searchtest.Fold, searchtest.Renderer{}, nil, search.Options{TypeCategories: map[string]int{"HD1080p": 5040}})
	var qbitFailedAt atomic.Int64

	e := &env{store: st}
	s := New(Config{App: cfg, Profile: prof, Version: "test", Now: func() time.Time { return now },
		Assets: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>app")}},
	}, Deps{
		Store: st, Catalogue: cat, Search: srch, Gate: func() ratelimit.GateState { return e.gate },
		RenameFailedAt: func() time.Time {
			if n := qbitFailedAt.Load(); n != 0 {
				return time.Unix(n, 0).UTC()
			}
			return time.Time{}
		},
		Torrent: func(http.ResponseWriter, *http.Request, int64) {},
	})
	e.Server = httptest.NewServer(s.Handler())
	t.Cleanup(e.Close)
	e.signIn(t)

	assertNoLeaks := func(t *testing.T, body string) {
		t.Helper()
		for _, secret := range []string{"secret-sonarr", "PLACEHOLDERKEY-UPSTREAM", "PLACEHOLDERKEY-SONARR", "upstream error", sonarrSrv.URL} {
			if strings.Contains(body, secret) {
				t.Errorf("response leaked %q: %s", secret, body)
			}
		}
	}

	// 1. Failed refresh with empty catalogue.
	if err := cat.Refresh(context.Background()); err == nil {
		t.Fatal("expected initial refresh to fail")
	}
	_, statusBody := e.do(t, "GET", "/ui/api/status", "")
	assertNoLeaks(t, statusBody)
	var stResp struct {
		Catalogue struct {
			On          bool       `json:"on"`
			Series      int        `json:"series"`
			RefreshedAt *time.Time `json:"refreshed_at"`
			FailedAt    *time.Time `json:"failed_at"`
		} `json:"catalogue"`
		Alerts []alert `json:"alerts"`
	}
	if err := json.Unmarshal([]byte(statusBody), &stResp); err != nil {
		t.Fatal(err)
	}
	if len(stResp.Alerts) != 1 || stResp.Alerts[0].Status != statusWarn || !strings.Contains(stResp.Alerts[0].Text, "Sonarr") || !strings.Contains(stResp.Alerts[0].Text, cat.FailedAt().UTC().Format("15:04 MST on 2 January")) {
		t.Fatalf("empty failed refresh alerts = %+v", stResp.Alerts)
	}
	if stResp.Catalogue.FailedAt == nil || stResp.Catalogue.RefreshedAt != nil || stResp.Catalogue.Series != 0 {
		t.Fatalf("empty failed refresh catalogue = %+v", stResp.Catalogue)
	}

	_, catBody := e.do(t, "GET", "/ui/api/catalogue", "")
	assertNoLeaks(t, catBody)
	var catResp struct {
		On          bool         `json:"on"`
		RefreshedAt *time.Time   `json:"refreshed_at"`
		FailedAt    *time.Time   `json:"failed_at"`
		Series      []seriesView `json:"series"`
	}
	if err := json.Unmarshal([]byte(catBody), &catResp); err != nil {
		t.Fatal(err)
	}
	if !catResp.On || catResp.RefreshedAt != nil || catResp.FailedAt == nil || len(catResp.Series) != 0 {
		t.Fatalf("empty failed /ui/api/catalogue = %+v", catResp)
	}

	// 2. Successful refresh removes Sonarr alert and populates series.
	failSonarr.Store(false)
	if err := cat.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	stResp = struct {
		Catalogue struct {
			On          bool       `json:"on"`
			Series      int        `json:"series"`
			RefreshedAt *time.Time `json:"refreshed_at"`
			FailedAt    *time.Time `json:"failed_at"`
		} `json:"catalogue"`
		Alerts []alert `json:"alerts"`
	}{}
	e.get(t, "/ui/api/status", &stResp)
	if len(stResp.Alerts) != 0 || stResp.Catalogue.FailedAt != nil || stResp.Catalogue.Series != 1 || stResp.Catalogue.RefreshedAt == nil {
		t.Fatalf("after recovery status = %+v", stResp)
	}

	// 3. Subsequent failed refresh keeps stored series and raises alert.
	failSonarr.Store(true)
	if err := cat.Refresh(context.Background()); err == nil {
		t.Fatal("expected second refresh to fail")
	}
	_, statusBody = e.do(t, "GET", "/ui/api/status", "")
	assertNoLeaks(t, statusBody)
	stResp = struct {
		Catalogue struct {
			On          bool       `json:"on"`
			Series      int        `json:"series"`
			RefreshedAt *time.Time `json:"refreshed_at"`
			FailedAt    *time.Time `json:"failed_at"`
		} `json:"catalogue"`
		Alerts []alert `json:"alerts"`
	}{}
	if err := json.Unmarshal([]byte(statusBody), &stResp); err != nil {
		t.Fatal(err)
	}
	if len(stResp.Alerts) != 1 || stResp.Alerts[0].Status != statusWarn || !strings.Contains(stResp.Alerts[0].Text, "last good catalogue stays in use") {
		t.Fatalf("stored failed refresh alerts = %+v", stResp.Alerts)
	}
	_, catBody = e.do(t, "GET", "/ui/api/catalogue", "")
	assertNoLeaks(t, catBody)
	catResp = struct {
		On          bool         `json:"on"`
		RefreshedAt *time.Time   `json:"refreshed_at"`
		FailedAt    *time.Time   `json:"failed_at"`
		Series      []seriesView `json:"series"`
	}{}
	if err := json.Unmarshal([]byte(catBody), &catResp); err != nil {
		t.Fatal(err)
	}
	if len(catResp.Series) != 1 || catResp.Series[0].Title != "Harbour Lights" || catResp.FailedAt == nil || catResp.RefreshedAt == nil {
		t.Fatalf("stored failed /ui/api/catalogue = %+v", catResp)
	}

	// 4. qBittorrent rename failure alert is raised and cleared.
	failSonarr.Store(false)
	if err := cat.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	qbTime := now.Add(-10 * time.Minute)
	qbitFailedAt.Store(qbTime.Unix())
	stResp = struct {
		Catalogue struct {
			On          bool       `json:"on"`
			Series      int        `json:"series"`
			RefreshedAt *time.Time `json:"refreshed_at"`
			FailedAt    *time.Time `json:"failed_at"`
		} `json:"catalogue"`
		Alerts []alert `json:"alerts"`
	}{}
	e.get(t, "/ui/api/status", &stResp)
	if len(stResp.Alerts) != 1 || stResp.Alerts[0].Status != statusWarn || !strings.Contains(stResp.Alerts[0].Text, "qBittorrent") || !strings.Contains(stResp.Alerts[0].Text, qbTime.UTC().Format("15:04 MST on 2 January")) {
		t.Fatalf("qbit failed alerts = %+v", stResp.Alerts)
	}
	qbitFailedAt.Store(0)
	stResp = struct {
		Catalogue struct {
			On          bool       `json:"on"`
			Series      int        `json:"series"`
			RefreshedAt *time.Time `json:"refreshed_at"`
			FailedAt    *time.Time `json:"failed_at"`
		} `json:"catalogue"`
		Alerts []alert `json:"alerts"`
	}{}
	e.get(t, "/ui/api/status", &stResp)
	if len(stResp.Alerts) != 0 {
		t.Fatalf("qbit recovered alerts = %+v, want empty", stResp.Alerts)
	}
}
