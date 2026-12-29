// Package catalogue reads the optional Sonarr series list and matches stored releases to it, so
// the cache can answer Sonarr's id searches and serve each series in the one title form it needs.
package catalogue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/telemetry"
	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
)

const (
	requestTimeout = 30 * time.Second
	maxBody        = 64 << 20
)

var (
	reTrailingYear = regexp.MustCompile(`\s*\(((?:19|20)\d\d)\)\s*$`)
	// reYearTitle recognises a padded folded title that ends in a year: " still water 2015 ".
	reYearTitle = regexp.MustCompile(`^ (.+) (?:19|20)\d\d $`)
)

// seriesIndex is one series as the Matcher holds it.
type seriesIndex struct {
	series store.Series
	titles []string // padded folded titles that are real titles, not year-stripped guesses
}

// Matcher maps releases to Sonarr series. It is immutable once built, so it is safe for concurrent
// use. A nil Matcher matches nothing.
type Matcher struct {
	byID      map[int64]*seriesIndex
	tmdb      map[int64][]int64  // TMDB id to series ids
	mainExact map[string][]int64 // padded folded main title to series ids
	altExact  map[string][]int64 // padded folded alternate title to series ids
	stripped  map[string][]int64 // padded year-stripped title to series ids

	// Umbrella series (see umbrella.go); empty unless built by NewUmbrellaMatcher.
	umbrella       map[int64]bool
	umbByDay       map[int64][]umbrellaEp // episodes by air day number
	umbList        map[int64][]store.UmbrellaEpisode
	umbFrom, umbTo model.Date
	umbSpan        bool
}

// NewMatcher indexes series. A title "Name (YYYY)" is stored with and without the year; the
// year-stripped form only matches a release that carries no country tag, and only when it belongs
// to exactly one series. Explicit alternate titles stay distinct from generated year-stripped
// guesses, while a series' main title takes priority over another series' alternate title.
func NewMatcher(series []store.Series) *Matcher {
	m := &Matcher{
		byID:      map[int64]*seriesIndex{},
		tmdb:      map[int64][]int64{},
		mainExact: map[string][]int64{},
		altExact:  map[string][]int64{},
		stripped:  map[string][]int64{},
	}
	for _, se := range series {
		if se.TVDBID <= 0 {
			continue
		}
		idx := &seriesIndex{series: se}
		m.byID[se.TVDBID] = idx
		if se.TMDBID > 0 {
			m.tmdb[se.TMDBID] = appendID(m.tmdb[se.TMDBID], se.TVDBID)
		}
		guess := map[string]bool{}
		for _, t := range se.TitlesFold {
			if g := reYearTitle.FindStringSubmatch(t); g != nil {
				guess[" "+g[1]+" "] = true
			}
		}
		alt := map[string]bool{}
		for _, t := range se.AltTitlesFold {
			if t != "" {
				alt[t] = true
			}
		}
		main := " " + normalise.Fold(se.Title) + " "
		seen := map[string]bool{}
		addTitle := func(t string) {
			if t == "" || seen[t] {
				return
			}
			seen[t] = true
			if guess[t] && t != main && !alt[t] {
				m.stripped[t] = appendID(m.stripped[t], se.TVDBID)
				return
			}
			idx.titles = append(idx.titles, t)
			if main != "  " && t == main {
				m.mainExact[t] = appendID(m.mainExact[t], se.TVDBID)
			} else {
				m.altExact[t] = appendID(m.altExact[t], se.TVDBID)
			}
		}
		for _, t := range se.TitlesFold {
			addTitle(t)
		}
		for _, t := range se.AltTitlesFold {
			addTitle(t)
		}
	}
	return m
}

func (m *Matcher) lookupExact(padded string) []int64 {
	if ids := m.mainExact[padded]; len(ids) > 0 {
		return ids
	}
	return m.altExact[padded]
}

func appendID(ids []int64, id int64) []int64 {
	if slices.Contains(ids, id) {
		return ids
	}
	return append(ids, id)
}

// Len is the number of series in the catalogue.
func (m *Matcher) Len() int {
	if m == nil {
		return 0
	}
	return len(m.byID)
}

// Match finds the series a release belongs to. The release's folded name must equal a catalogue
// title, or, with no country tag, the year-stripped form of exactly one series. A release with a
// country tag matches only a title that contains that country code. An ambiguous match is no match.
func (m *Matcher) Match(k model.Keys) (store.Series, bool) {
	if m == nil {
		return store.Series{}, false
	}
	name := strings.TrimSpace(k.NameFold)
	if name == "" {
		return store.Series{}, false
	}
	var ids []int64
	if k.Country == "" {
		ids = m.lookupExact(" " + name + " ")
		if len(ids) == 0 {
			ids = m.stripped[" "+name+" "]
		}
	} else {
		cc := strings.ToLower(k.Country)
		cands := []string{name + " " + cc}
		if slices.Contains(strings.Fields(name), cc) {
			cands = append(cands, name)
		}
		for _, cand := range cands {
			for _, id := range m.mainExact[" "+cand+" "] {
				ids = appendID(ids, id)
			}
		}
		if len(ids) == 0 {
			for _, cand := range cands {
				for _, id := range m.altExact[" "+cand+" "] {
					ids = appendID(ids, id)
				}
			}
		}
	}
	if len(ids) != 1 {
		return store.Series{}, false
	}
	return m.byID[ids[0]].series, true
}

// MatchTMDB finds the single series with tmdbID. An ambiguous or unknown id returns false.
func (m *Matcher) MatchTMDB(tmdbID int64) (store.Series, bool) {
	if m == nil || tmdbID <= 0 {
		return store.Series{}, false
	}
	ids := m.tmdb[tmdbID]
	if len(ids) != 1 {
		return store.Series{}, false
	}
	return m.byID[ids[0]].series, true
}

// MatchRelease finds the series a release belongs to, trying its TMDB id first and falling back
// to name matching when the TMDB id is absent, unmapped or ambiguous.
func (m *Matcher) MatchRelease(tmdbID *int64, k model.Keys) (store.Series, bool) {
	if m == nil {
		return store.Series{}, false
	}
	if tmdbID != nil {
		if se, ok := m.MatchTMDB(*tmdbID); ok {
			return se, true
		}
	}
	return m.Match(k)
}

// SeriesFor resolves the series a stored release belongs to for rendering, checking its TVDB id
// first (without falling back to another series if that TVDB id is unknown to the catalogue), then
// its TMDB id, and finally name matching.
func (m *Matcher) SeriesFor(r model.Release, k model.Keys) (store.Series, bool) {
	if m == nil {
		return store.Series{}, false
	}
	if r.TVDBID != nil {
		if idx := m.byID[*r.TVDBID]; idx != nil {
			return idx.series, true
		}
		return store.Series{}, false
	}
	return m.MatchRelease(r.TMDBID, k)
}

// Annotate sets a release's TVDB id from the catalogue when it has none. An id already on the
// release (from an import) is never replaced.
func (m *Matcher) Annotate(r *model.Release, k model.Keys) {
	if r.TVDBID != nil {
		return
	}
	if se, ok := m.MatchRelease(r.TMDBID, k); ok {
		id := se.TVDBID
		r.TVDBID, r.TVDBSource = &id, model.TVDBSourceCatalogue
	}
}

// TitlesFor returns the padded folded titles of one series (its title, alternate titles and the
// "Name (YYYY)" forms), for matching a name against that series. Year-stripped guesses are left
// out: a release matched that way already carries the series' TVDB id. It returns nil for an
// unknown series.
func (m *Matcher) TitlesFor(tvdbID int64) []string {
	if m == nil || m.byID[tvdbID] == nil {
		return nil
	}
	return slices.Clone(m.byID[tvdbID].titles)
}

// SeriesTitle returns the Sonarr title of a series, or "" for an unknown series.
func (m *Matcher) SeriesTitle(tvdbID int64) string {
	if m == nil || m.byID[tvdbID] == nil {
		return ""
	}
	return m.byID[tvdbID].series.Title
}

// SeriesType returns "standard", "daily" or "anime", or "" for an unknown series.
func (m *Matcher) SeriesType(tvdbID int64) string {
	if m == nil || m.byID[tvdbID] == nil {
		return ""
	}
	return m.byID[tvdbID].series.SeriesType
}

// Catalogue fetches the Sonarr series list and keeps the store and the Matcher in step with it.
type Catalogue struct {
	st        *store.Store
	url       string
	apiKey    string
	client    *http.Client
	now       func() time.Time
	matcher   atomic.Pointer[Matcher]
	at        atomic.Int64 // unix seconds of the last good refresh, 0 when none
	failedAt  atomic.Int64 // unix seconds of the failed refresh if the last Refresh failed, 0 otherwise
	collector *telemetry.Collector
	// umbrella holds the TVDB ids of the umbrella series, set by WithUmbrella.
	umbrella []int64
}

// New builds a Catalogue that reads {baseURL}/api/v3/series with the Sonarr API key.
func New(st *store.Store, baseURL, apiKey string) *Catalogue {
	client := &http.Client{
		Timeout:       requestTimeout,
		Transport:     otelhttp.NewTransport(http.DefaultTransport),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	c := &Catalogue{st: st, url: strings.TrimRight(baseURL, "/"), apiKey: apiKey, client: client, now: time.Now}
	c.collector = telemetry.NewCollector(config.CatalogueCollectorName)
	c.matcher.Store(NewMatcher(nil))
	return c
}

// Matcher returns the current matcher. It is never nil.
func (c *Catalogue) Matcher() *Matcher { return c.matcher.Load() }

// RefreshedAt is the time of the last good refresh or Load, or the zero time.
func (c *Catalogue) RefreshedAt() time.Time {
	if n := c.at.Load(); n != 0 {
		return time.Unix(n, 0).UTC()
	}
	return time.Time{}
}

// FailedAt is the time of the failed refresh if the most recent Refresh failed, or the zero time.
func (c *Catalogue) FailedAt() time.Time {
	if c == nil {
		return time.Time{}
	}
	if n := c.failedAt.Load(); n != 0 {
		return time.Unix(n, 0).UTC()
	}
	return time.Time{}
}

// Load reads the stored catalogue, so matching works before the first refresh after a restart.
func (c *Catalogue) Load(ctx context.Context) error {
	series, at, err := c.st.Catalogue(ctx)
	if err != nil {
		return fmt.Errorf("load catalogue: %w", err)
	}
	eps, err := c.st.UmbrellaEpisodes(ctx)
	if err != nil {
		return fmt.Errorf("load catalogue: %w", err)
	}
	c.matcher.Store(NewUmbrellaMatcher(series, c.umbrella, eps))
	if !at.IsZero() {
		c.at.Store(at.Unix())
	}
	return nil
}

type sonarrSeries struct {
	ID              int64  `json:"id"`
	TVDBID          int64  `json:"tvdbId"`
	TMDBID          int64  `json:"tmdbId"`
	Title           string `json:"title"`
	CleanTitle      string `json:"cleanTitle"`
	SeriesType      string `json:"seriesType"`
	AlternateTitles []struct {
		Title string `json:"title"`
	} `json:"alternateTitles"`
}

func (c *Catalogue) fetch(ctx context.Context) ([]sonarrSeries, error) {
	var out []sonarrSeries
	if err := c.getJSON(ctx, "series", "/api/v3/series", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// getJSON reads one Sonarr API path into out, with the API key and the request timeout.
func (c *Catalogue) getJSON(ctx context.Context, what, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+path, nil)
	if err != nil {
		return errors.New("sonarr: bad url")
	}
	req.Header.Set("X-Api-Key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("sonarr %s request: %w", what, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return fmt.Errorf("sonarr %s request: redirect (status %d), configure the final URL", what, resp.StatusCode)
	case http.StatusOK:
	default:
		return fmt.Errorf("sonarr %s request: status %d", what, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("sonarr %s response: %w", what, err)
	}
	return nil
}

// foldTitles appends the padded folded forms of one title to into: the title itself and, for
// "Name (YYYY)", the name without the year. Duplicates and empty forms are left out.
func foldTitles(raw string, into []string) []string {
	add := func(s string) {
		if f := normalise.Fold(s); f != "" {
			if p := " " + f + " "; !slices.Contains(into, p) {
				into = append(into, p)
			}
		}
	}
	add(raw)
	if loc := reTrailingYear.FindStringIndex(raw); loc != nil {
		add(raw[:loc[0]])
	}
	return into
}

func toStoreSeries(in []sonarrSeries) []store.Series {
	out := make([]store.Series, 0, len(in))
	for _, s := range in {
		if s.TVDBID <= 0 {
			continue
		}
		title := s.Title
		if title == "" {
			title = s.CleanTitle
		}
		typ := strings.ToLower(s.SeriesType)
		if typ == "" {
			typ = "standard"
		}
		titles := foldTitles(title, nil)
		var altTitles []string
		for _, a := range s.AlternateTitles {
			if f := normalise.Fold(a.Title); f != "" {
				if p := " " + f + " "; !slices.Contains(altTitles, p) {
					altTitles = append(altTitles, p)
				}
			}
			titles = foldTitles(a.Title, titles)
		}
		if len(titles) == 0 {
			continue
		}
		var tmdbID int64
		if s.TMDBID > 0 {
			tmdbID = s.TMDBID
		}
		out = append(out, store.Series{TVDBID: s.TVDBID, TMDBID: tmdbID, Title: title, SeriesType: typ, TitlesFold: titles, AltTitlesFold: altTitles})
	}
	return out
}

// Refresh reads the series list and the umbrella series' episodes, replaces the stored catalogue
// and recomputes the TVDB id of every stored release. A failure before the store is written leaves
// the old catalogue, the old episodes, the old ids and the old matcher in place.
func (c *Catalogue) Refresh(ctx context.Context) error {
	ctx, span := otel.Tracer("github.com/rknightion/rss2torznab/internal/catalogue").Start(ctx, semconv.CatalogueRefreshSpan, trace.WithNewRoot())
	defer span.End()
	start := c.now()
	err := c.refresh(ctx)
	// A refresh that shutdown cut short is not a collection.
	if err == nil {
		c.failedAt.Store(0)
		c.collector.Done(ctx, c.now().Sub(start), "")
	} else if ctx.Err() == nil {
		c.failedAt.Store(c.now().UTC().Unix())
		c.collector.Done(ctx, c.now().Sub(start), errorType(err))
	}
	if err != nil {
		span.SetStatus(codes.Error, err.Error()) // Sonarr's key travels in a header, never in a URL
	}
	return err
}

// errStore marks a refresh that failed in the local store rather than in Sonarr.
var errStore = errors.New("catalogue store")

// errorType is the error.type of a refresh, empty when it succeeded.
func errorType(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errStore):
		return "store_error"
	}
	return "sonarr_error"
}

func (c *Catalogue) refresh(ctx context.Context) error {
	raw, err := c.fetch(ctx)
	if err != nil {
		return err
	}
	series := toStoreSeries(raw)
	eps, err := c.fetchUmbrella(ctx, raw)
	if err != nil {
		return fmt.Errorf("refresh catalogue: umbrella episodes: %w", err)
	}
	m := NewUmbrellaMatcher(series, c.umbrella, eps)

	at := c.now().UTC().Truncate(time.Second)
	matched, err := c.st.ReplaceCatalogueUmbrellaAndTVDB(ctx, series, eps, at, func(tmdbID *int64, nameFold, country string) (int64, bool) {
		if se, ok := m.MatchRelease(tmdbID, model.Keys{NameFold: nameFold, Country: country}); ok {
			return se.TVDBID, true
		}
		return 0, false
	})
	if err != nil {
		return fmt.Errorf("refresh catalogue: store: %w: %w", errStore, err)
	}
	c.matcher.Store(m)
	c.at.Store(at.Unix())
	trace.SpanFromContext(ctx).SetAttributes(semconv.CatalogueSeriesCountKey.Int(len(series)), semconv.CatalogueMatchedReleasesKey.Int(matched))
	slog.InfoContext(ctx, "catalogue refreshed", "series", len(series), "matched_releases", matched, "umbrella_episodes", len(eps))
	return nil
}

// Run refreshes after first, then every interval, until ctx ends. A failed refresh is logged and
// retried at the next interval.
func (c *Catalogue) Run(ctx context.Context, first, interval time.Duration) {
	defer c.collector.ReportLastSuccess(c.RefreshedAt)()
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.Refresh(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "catalogue refresh failed", "err", err)
			}
			t.Reset(interval)
		}
	}
}
