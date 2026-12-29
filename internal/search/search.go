// Package search turns Torznab parameters into store queries and the result into Torznab items.
//
// It does the query planning (request shape, qualifiers, catalogue ids), chooses which title forms
// each release is served in, applies name echo for catalogue matches, and pages by emitted items.
package search

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/store"
)

// MaxLimit is the largest page size served.
const MaxLimit = 100

// Folder folds query text the way the normaliser folds names (the normaliser's Fold).
type Folder func(string) string

// Renderer renders one title form of a release. name is "" for the derived name, or the catalogue
// title for name echo. ok is false when the release cannot be rendered in that form.
type Renderer interface {
	Render(r model.Release, k model.Keys, form model.FormSet, name string) (title string, ok bool)
}

// Catalogue is the optional Sonarr series lookup. A nil Catalogue means it is off.
type Catalogue interface {
	// TitlesFor returns every folded, space-padded title of the series.
	TitlesFor(tvdbID int64) []string
	// SeriesType returns "standard", "daily" or "anime", or "" for an unknown series.
	SeriesType(tvdbID int64) string
	// MatchSeriesType resolves a release's series (by TVDB id, TMDB id, then name) and returns its
	// series type and canonical Sonarr title.
	MatchSeriesType(r model.Release, k model.Keys) (seriesType string, title string, ok bool)
}

// Umbrella is the optional umbrella-series side of a Catalogue. An umbrella series is a TVDB series
// whose episodes are separate programmes (season = year); releases name the programme, not the
// series, so they are matched to its episodes by air date and title. A Catalogue that does not
// implement Umbrella serves no umbrella items.
type Umbrella interface {
	// UmbrellaName returns the Sonarr title of an umbrella series.
	UmbrellaName(tvdbID int64) (string, bool)
	// UmbrellaByTitle resolves a query to the one umbrella series with that title or alias.
	UmbrellaByTitle(q string) (int64, bool)
	// UmbrellaEpisodes returns the episodes of an umbrella series that Sonarr searches for in a season.
	UmbrellaEpisodes(tvdbID int64, season int) []store.UmbrellaEpisode
	// UmbrellaSpan returns the first and last air dates of every umbrella episode.
	UmbrellaSpan() (from, to model.Date, ok bool)
	// MatchUmbrella returns the umbrella episodes a release is, at most one for each series.
	MatchUmbrella(h store.Hit) []store.UmbrellaEpisode
	// IsStrand reports whether a release is named after an umbrella series, so that its own season and
	// episode numbers must not be served.
	IsStrand(h store.Hit) bool
}

// EpisodeRenderer is the optional side of a Renderer that renders a release in standard form as
// episode SxxEyy of a named umbrella series. A Renderer without it serves no umbrella items.
type EpisodeRenderer interface {
	RenderEpisode(r model.Release, k model.Keys, name string, season, episode int) (string, bool)
}

// Store is the part of the store that search uses.
type Store interface {
	Search(ctx context.Context, q store.SearchQuery) ([]store.Hit, error)
	Latest(ctx context.Context, f store.Filter, n int) ([]store.Hit, error)
	// DatedBetween returns the releases dated (air date, else published UTC date) in [from, to].
	DatedBetween(ctx context.Context, f store.Filter, from, to model.Date) ([]store.Hit, error)
	CountItems(ctx context.Context, f store.Filter, twinMask int) (releases, twins int, err error)
}

// Options are the deployment's serving rules.
type Options struct {
	CountryTags        []string // profile country codes, any case
	ExcludeTypes       []string // site types never served (Radio)
	ExcludeCategoryIDs []int    // site.exclude_categories
	// TypeCategories maps each served site type to its Torznab category (CatSD, CatHD or CatUHD).
	// A type missing from it is never served. It comes from the deployment's site.types.
	TypeCategories map[string]int
}

// Episode is a parsed ep parameter: a number, or a month and day (ep=MM/DD).
type Episode struct {
	Number     int
	Month, Day int
	IsDate     bool
}

// ParseEp parses "N" or "MM/DD".
func ParseEp(s string) (Episode, error) {
	if m, d, ok := strings.Cut(s, "/"); ok {
		mm, e1 := atoi(m)
		dd, e2 := atoi(d)
		if e1 != nil || e2 != nil || mm < 1 || mm > 12 || dd < 1 || dd > 31 {
			return Episode{}, fmt.Errorf("invalid ep %q", s)
		}
		return Episode{Month: mm, Day: dd, IsDate: true}, nil
	}
	n, err := atoi(s)
	if err != nil {
		return Episode{}, fmt.Errorf("invalid ep %q", s)
	}
	return Episode{Number: n}, nil
}

// atoi parses a non-negative decimal integer made only of digits.
func atoi(s string) (int, error) {
	if s == "" || len(s) > 9 {
		return 0, fmt.Errorf("not a number")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("not a number")
		}
	}
	return strconv.Atoi(s)
}

// Params are the validated Torznab parameters.
type Params struct {
	T      string // "search" or "tvsearch"
	Q      string
	TVDBID *int64
	Season *int
	Ep     *Episode
	// Cats are the requested category ids. Nil means no cat parameter (all); non-nil and empty means
	// the request named only categories this indexer does not serve.
	Cats   []int
	Offset int
	Limit  int
}

// Torznab categories.
const (
	CatTV  = 5000
	CatSD  = 5030
	CatHD  = 5040
	CatUHD = 5045
)

// ParseCats parses a cat parameter. See Params.Cats for the nil and empty meanings.
func ParseCats(s string) []int {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	out := []int{}
	for p := range strings.SplitSeq(s, ",") {
		if n, err := atoi(strings.TrimSpace(p)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// typesFor returns the site types served for the requested categories, sorted. Types with no TV
// category are never served, so every item has a category.
func (s *Searcher) typesFor(cats []int) []string {
	var out []string
	for t, c := range s.opts.TypeCategories {
		if cats == nil || slices.Contains(cats, CatTV) || slices.Contains(cats, c) {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out
}

// Item is one emitted Torznab item: one form of one release.
type Item struct {
	Release model.Release
	Keys    model.Keys
	Form    model.FormSet // zero when the title is served as raw text
	Title   string
	// Umbrella is the umbrella episode the release is served as, or nil.
	Umbrella *store.UmbrellaEpisode
	// rawForm preserves the originating form when a multi-form item falls back to raw text (Form = 0),
	// so secondary forms keep their GUID suffix and never collide with the primary item.
	rawForm model.FormSet
}

func formName(f model.FormSet) string {
	switch f {
	case model.FormDaily:
		return "daily"
	case model.FormPack:
		return "pack"
	case model.FormOneOff:
		return "oneoff"
	default:
		return "standard"
	}
}

// FormName is the form query value of the item's download URL.
func (i Item) FormName() string {
	if i.Umbrella != nil {
		return "umbrella"
	}
	return formName(i.Form)
}

var formOrder = []model.FormSet{model.FormStandard, model.FormDaily, model.FormPack, model.FormOneOff}

// GUID is stable across polls and normaliser versions: the release's first form has the plain guid
// and each other form of the same release a suffix.
func (i Item) GUID() string {
	g := fmt.Sprintf("rss2torznab-%d", i.Release.TorrentID)
	if e := i.Umbrella; e != nil {
		return fmt.Sprintf("%s-umbrella-%d-S%02dE%02d", g, e.TVDBID, e.Season, e.Episode)
	}
	f := i.Form
	if f == 0 {
		f = i.rawForm
	}
	if f == 0 || f == firstForm(i.Keys.Forms) {
		return g
	}
	return g + "-" + formName(f)
}

func firstForm(fs model.FormSet) model.FormSet {
	for _, f := range formOrder {
		if fs.Has(f) {
			return f
		}
	}
	return 0
}

// Result is one page of items.
type Result struct {
	Items  []Item
	Offset int
	Total  int
}

// Searcher answers Torznab queries from the store.
type Searcher struct {
	st   Store
	fold Folder
	rend Renderer
	cat  Catalogue
	opts Options
	// umb and erend are set when cat and rend can serve umbrella series.
	umb    Umbrella
	erend  EpisodeRenderer
	counts countCache
}

// New builds a Searcher. cat may be nil.
func New(st Store, fold Folder, rend Renderer, cat Catalogue, opts Options) *Searcher {
	opts.TypeCategories = maps.Clone(opts.TypeCategories)
	s := &Searcher{st: st, fold: fold, rend: rend, cat: cat, opts: opts}
	u, uok := cat.(Umbrella)
	e, eok := rend.(EpisodeRenderer)
	if uok && eok {
		s.umb, s.erend = u, e
	}
	return s
}

// CategoryOf returns the Torznab category the deployment maps a site type to.
func (s *Searcher) CategoryOf(siteType string) (int, bool) {
	c, ok := s.opts.TypeCategories[siteType]
	return c, ok
}

// shape is the request shape of the design's table, which decides the forms served.
type shape int

const (
	shapeRSS    shape = iota // no query at all
	shapeText                // q or tvdbid, no season or ep
	shapeEp                  // numeric ep
	shapeDate                // season=YYYY and ep=MM/DD
	shapeSeason              // season N
	shapeYear                // season YYYY, no ep
)

type plan struct {
	q     store.SearchQuery
	shape shape
	tvdb  *int64
	// titles is the catalogue's set of titles for the requested series, for tvdbid searches.
	titles map[string]bool
}

// Do runs one query.
func (s *Searcher) Do(ctx context.Context, p Params) (Result, error) {
	limit := p.Limit
	if limit <= 0 || limit > MaxLimit {
		limit = MaxLimit
	}
	offset := max(p.Offset, 0)
	res := Result{Offset: offset}
	types := s.typesFor(p.Cats)
	if len(types) == 0 {
		return res, nil
	}
	filter := store.Filter{Types: types, ExcludeTypes: s.opts.ExcludeTypes, ExcludeCategoryIDs: s.opts.ExcludeCategoryIDs}
	pl, ok := s.plan(p, filter)
	if !ok {
		return res, nil
	}
	var plans []itemPlan
	if pl.shape == shapeRSS {
		// A release can emit no item (a strand's own pack), so read on until the page is full.
		var hits []store.Hit
		n := offset + limit
		for ; ; n *= 2 {
			var err error
			if hits, err = s.st.Latest(ctx, filter, n); err != nil {
				return res, err
			}
			plans = s.expand(hits, pl)
			if len(plans) >= offset+limit || len(hits) < n {
				break
			}
		}
		if len(hits) < n {
			// The whole filtered store was read, so the count is exact.
			res.Total = len(plans)
		} else {
			// An upper estimate: it counts a catalogue-matched twin as two items, and an umbrella
			// match whose title cannot be rendered as one.
			total, err := s.rssTotal(ctx, filter)
			if err != nil {
				return res, err
			}
			res.Total = max(total, len(plans))
		}
	} else {
		hits, err := s.st.Search(ctx, pl.q)
		if err != nil {
			return res, err
		}
		plans, err = s.umbrellaSearch(ctx, p, filter, s.expand(hits, pl))
		if err != nil {
			return res, err
		}
		res.Total = len(plans)
	}
	if offset >= len(plans) {
		return res, nil
	}
	res.Items = s.renderPage(plans[offset:min(len(plans), offset+limit)])
	return res, nil
}

// rssTotal counts items in the whole filtered store: one per release, plus one for each extra form of
// a release that has two (standard and daily, or daily and one-off), plus one for each release that
// matches an umbrella episode.
func (s *Searcher) rssTotal(ctx context.Context, f store.Filter) (int, error) {
	n, twins, err := s.st.CountItems(ctx, f, int(model.FormStandard|model.FormDaily))
	if err != nil {
		return 0, err
	}
	_, twins2, err := s.st.CountItems(ctx, f, int(model.FormDaily|model.FormOneOff))
	if err != nil {
		return 0, err
	}
	umb, err := s.umbrellaCount(ctx, f, fmt.Sprintf("%v|%d|%d|%d", f, n, twins, twins2))
	if err != nil {
		return 0, err
	}
	return n + twins + twins2 + umb, nil
}

// umbrellaCountTTL bounds how long a cached umbrella count is reused while the store's counts are
// unchanged. Counting reads every dated release, which is slow on a large store, and RSS is polled
// often; a count a few minutes stale only shifts an estimated total.
const umbrellaCountTTL = 15 * time.Minute

// countCache holds the last umbrella count and the counts and span it was taken for.
type countCache struct {
	mu  sync.Mutex
	key string
	n   int
	exp time.Time
}

// addDays moves a date by n days.
func addDays(d model.Date, n int) model.Date {
	t := time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
	return model.Date{Year: t.Year(), Month: int(t.Month()), Day: t.Day()}
}

// umbrellaCandidates reads the releases that could be an episode aired from first to last: dated
// from the day before first to two days after last (the matching window).
func (s *Searcher) umbrellaCandidates(ctx context.Context, f store.Filter, first, last model.Date) ([]store.Hit, error) {
	return s.st.DatedBetween(ctx, f, addDays(first, -1), addDays(last, 2))
}

// umbrellaCount counts the releases in the filtered store that match an umbrella episode. base
// identifies the filter and the store's counts; a count taken for the same base and episode span
// within umbrellaCountTTL is reused.
func (s *Searcher) umbrellaCount(ctx context.Context, f store.Filter, base string) (int, error) {
	if s.umb == nil {
		return 0, nil
	}
	first, last, ok := s.umb.UmbrellaSpan()
	if !ok {
		return 0, nil
	}
	key := base + "|" + first.String() + "|" + last.String()
	now := time.Now()
	s.counts.mu.Lock()
	defer s.counts.mu.Unlock()
	if s.counts.key == key && now.Before(s.counts.exp) {
		return s.counts.n, nil
	}
	hits, err := s.umbrellaCandidates(ctx, f, first, last)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, h := range hits {
		n += len(s.umb.MatchUmbrella(h))
	}
	s.counts.key, s.counts.n, s.counts.exp = key, n, now.Add(umbrellaCountTTL)
	return n, nil
}

type itemPlan struct {
	item Item
	echo string
}

func itemPlans(items []Item) []itemPlan {
	if len(items) == 0 {
		return nil
	}
	out := make([]itemPlan, len(items))
	for i, it := range items {
		out[i] = itemPlan{item: it}
	}
	return out
}

// renderPage renders the titles of the items on the returned page. Umbrella items are already
// rendered (a failed episode render drops the item, which affects Total), and form-0 releases keep
// their raw title.
func (s *Searcher) renderPage(page []itemPlan) []Item {
	out := make([]Item, len(page))
	for i, p := range page {
		it := p.item
		if it.Umbrella == nil && it.Form != 0 {
			if t, ok := s.rend.Render(it.Release, it.Keys, it.Form, p.echo); ok {
				it.Title = t
			} else {
				it.Form = 0
			}
		}
		out[i] = it
	}
	return out
}

// umbrellaSearch adds matching umbrella episodes to a tvsearch for a named umbrella series and
// season, optionally with a numeric episode. An episode replaces an ordinary item for the same
// release in place or is appended if the release is new. Already planned umbrella items stay put.
// Other requests leave plans unchanged.
func (s *Searcher) umbrellaSearch(ctx context.Context, p Params, f store.Filter, plans []itemPlan) ([]itemPlan, error) {
	if s.umb == nil || p.T != "tvsearch" || p.Season == nil || (p.Ep != nil && p.Ep.IsDate) {
		return plans, nil
	}
	var id int64
	var ok bool
	switch {
	case p.TVDBID != nil:
		id = *p.TVDBID
	case strings.TrimSpace(p.Q) != "":
		if id, ok = s.umb.UmbrellaByTitle(p.Q); !ok {
			return plans, nil
		}
	default:
		return plans, nil
	}
	name, ok := s.umb.UmbrellaName(id)
	if !ok {
		return plans, nil
	}
	type key struct{ season, episode int }
	want := map[key]bool{}
	var first, last model.Date
	for _, e := range s.umb.UmbrellaEpisodes(id, *p.Season) {
		if _, n := e.Numbers(); p.Ep != nil && n != p.Ep.Number {
			continue
		}
		if len(want) == 0 || e.AirDate.String() < first.String() {
			first = e.AirDate
		}
		if len(want) == 0 || e.AirDate.String() > last.String() {
			last = e.AirDate
		}
		want[key{e.Season, e.Episode}] = true
	}
	if len(want) == 0 {
		return plans, nil
	}
	hits, err := s.umbrellaCandidates(ctx, f, first, last)
	if err != nil {
		return nil, err
	}
	byTorrent := make(map[int64]int, len(plans))
	for i, pl := range plans {
		byTorrent[pl.item.Release.TorrentID] = i
	}
	for _, h := range hits {
		torrentID := h.Release.TorrentID
		i, exists := byTorrent[torrentID]
		if exists && plans[i].item.Umbrella != nil {
			continue
		}
		for _, e := range s.umb.MatchUmbrella(h) {
			if e.TVDBID != id || !want[key{e.Season, e.Episode}] {
				continue
			}
			it, ok := s.umbrellaItem(h, e, name)
			if !ok {
				continue
			}
			if exists {
				plans[i] = itemPlan{item: it}
			} else {
				byTorrent[torrentID] = len(plans)
				plans = append(plans, itemPlan{item: it})
			}
			break
		}
	}
	return plans, nil
}

// umbrellaItem serves a release as episode e of the umbrella series called name, with that
// series' TVDB id.
func (s *Searcher) umbrellaItem(h store.Hit, e store.UmbrellaEpisode, name string) (Item, bool) {
	season, episode := e.Numbers()
	t, ok := s.erend.RenderEpisode(h.Release, h.Keys, name, season, episode)
	if !ok {
		return Item{}, false
	}
	r := h.Release
	id := e.TVDBID
	r.TVDBID, r.TVDBSource = &id, model.TVDBSourceCatalogue
	return Item{Release: r, Keys: h.Keys, Form: model.FormStandard, Title: t, Umbrella: &e}, true
}

// umbrellaItems returns a release as each umbrella episode it matches.
func (s *Searcher) umbrellaItems(h store.Hit) []Item {
	var out []Item
	for _, e := range s.umb.MatchUmbrella(h) {
		name, ok := s.umb.UmbrellaName(e.TVDBID)
		if !ok {
			continue
		}
		if it, ok := s.umbrellaItem(h, e, name); ok {
			out = append(out, it)
		}
	}
	return out
}

func (s *Searcher) isCountry(tok string) bool {
	return slices.ContainsFunc(s.opts.CountryTags, func(c string) bool { return strings.EqualFold(c, tok) })
}

func isYear(tok string) bool {
	if len(tok) != 4 {
		return false
	}
	_, err := atoi(tok)
	return err == nil
}

// plan turns the parameters into a store query. ok is false when the request can match nothing.
// MaxQueryWords is how many distinct words of q take part in a search. Each becomes an AND'd LIKE
// term in SQL, and SQLite refuses an expression about a thousand terms deep. The limit lives here,
// where the words are made, so it holds for every caller; the HTTP edge caps the raw q length too.
const MaxQueryWords = 32

// boundTokens drops repeated words (a repeat adds no condition) and keeps the first MaxQueryWords.
func boundTokens(toks []string) []string {
	seen := make(map[string]bool, len(toks))
	out := make([]string, 0, min(len(toks), MaxQueryWords))
	for _, t := range toks {
		if seen[t] {
			continue
		}
		seen[t] = true
		if out = append(out, t); len(out) == MaxQueryWords {
			break
		}
	}
	return out
}

func (s *Searcher) plan(p Params, f store.Filter) (plan, bool) {
	pl := plan{q: store.SearchQuery{Filter: f, IncludeEpisodeTitle: p.T == "search"}, tvdb: p.TVDBID}
	q := &pl.q
	hasText := false
	if p.TVDBID != nil {
		// An id search ignores q: Sonarr's q beside an id is a title that may not match the catalogue's.
		q.TVDBID = p.TVDBID
		if s.cat != nil {
			pl.titles = map[string]bool{}
			for _, t := range s.cat.TitlesFor(*p.TVDBID) {
				t = pad(t)
				pl.titles[t] = true
				// A title ending in a country code also names a release tagged with that country,
				// whose folded name has no code (the code is a separate key).
				if w := strings.Fields(t); len(w) > 1 && s.isCountry(w[len(w)-1]) {
					q.NameIn = append(q.NameIn, pad(strings.Join(w[:len(w)-1], " ")))
				}
				q.NameIn = append(q.NameIn, t)
			}
		}
		hasText = true
	} else if strings.TrimSpace(p.Q) != "" {
		toks := strings.Fields(s.fold(p.Q))
		for len(toks) > 1 {
			last := toks[len(toks)-1]
			if q.QualYear == nil && isYear(last) {
				y, _ := atoi(last)
				q.QualYear = &y
			} else if q.QualCountry == "" && s.isCountry(last) {
				q.QualCountry = strings.ToUpper(last)
			} else {
				break
			}
			toks = toks[:len(toks)-1]
		}
		if len(toks) == 0 {
			return pl, false
		}
		q.Tokens = boundTokens(toks)
		hasText = true
	}
	switch {
	case p.Ep != nil && p.Ep.IsDate:
		if p.Season == nil || *p.Season < 1900 {
			return pl, false
		}
		d := model.Date{Year: *p.Season, Month: p.Ep.Month, Day: p.Ep.Day}
		if !d.Valid() {
			return pl, false
		}
		q.AirDate = &d
		pl.shape = shapeDate
	case p.Ep != nil:
		n := p.Ep.Number
		q.Episode = &n
		q.Season = p.Season
		pl.shape = shapeEp
	case p.Season != nil && *p.Season >= 1900:
		q.SeasonOrYear = p.Season
		pl.shape = shapeYear
	case p.Season != nil:
		q.Season = p.Season
		pl.shape = shapeSeason
	case hasText:
		pl.shape = shapeText
	default:
		pl.shape = shapeRSS
	}
	return pl, true
}

func pad(s string) string { return " " + strings.TrimSpace(s) + " " }

// expand turns hits into item plans in order: each release's forms in a fixed order, and in RSS its
// umbrella item after them.
func (s *Searcher) expand(hits []store.Hit, pl plan) []itemPlan {
	plans := make([]itemPlan, 0, len(hits))
	for _, h := range hits {
		if !s.acceptTVDB(h, pl) {
			continue
		}
		plans = append(plans, s.itemsFor(h, pl)...)
		if pl.shape == shapeRSS {
			if s.umb != nil && !s.umb.IsStrand(h) {
				plans = append(plans, itemPlans(s.umbrellaItems(h))...)
			}
		}
	}
	return plans
}

// acceptTVDB filters hits for an id search: a release with a stored TVDB id matches only when that
// id equals the requested one; a release with no id falls back to the catalogue's titles with the
// country rule (a country-tagged release matches only a title carrying its country code, and any
// other release needs an exact title).
func (s *Searcher) acceptTVDB(h store.Hit, pl plan) bool {
	if pl.tvdb == nil {
		return true
	}
	if h.Release.TVDBID != nil {
		return *h.Release.TVDBID == *pl.tvdb
	}
	want := pad(h.Keys.NameFold)
	if h.Keys.Country != "" {
		want = pad(strings.TrimSpace(h.Keys.NameFold) + " " + strings.ToLower(h.Keys.Country))
	}
	return pl.titles[want]
}

func (s *Searcher) itemsFor(h store.Hit, pl plan) []itemPlan {
	if s.umb != nil && s.umb.IsStrand(h) {
		if items := s.umbrellaItems(h); len(items) > 0 {
			return itemPlans(items)
		}
		// Unmatched: Sonarr would read its season as TVDB or scene numbering and take a wrong episode.
		h.Keys.Forms &^= model.FormStandard | model.FormPack
		if h.Keys.Forms == 0 {
			return nil
		}
	}
	var seriesType, echo string
	typed := false
	if s.cat != nil {
		if st, title, ok := s.cat.MatchSeriesType(h.Release, h.Keys); ok {
			seriesType, echo, typed = st, title, true
		} else if pl.tvdb != nil && h.Release.TVDBID == nil {
			if st := s.cat.SeriesType(*pl.tvdb); st != "" {
				seriesType, typed = st, true
			}
		}
	}
	forms := chooseForms(pl.shape, h.Keys.Forms, seriesType, typed)
	out := make([]itemPlan, 0, len(forms))
	for _, f := range forms {
		var rawForm model.FormSet
		if len(forms) > 1 {
			rawForm = f
		}
		out = append(out, itemPlan{
			item: Item{Release: h.Release, Keys: h.Keys, Form: f, Title: h.Release.RawTitle, rawForm: rawForm},
			echo: echo,
		})
	}
	return out
}

// pick returns the first preferred form the release has, else its first form.
func pick(fs model.FormSet, prefs ...model.FormSet) model.FormSet {
	for _, f := range prefs {
		if fs.Has(f) {
			return f
		}
	}
	return firstForm(fs)
}

// chooseForms implements the design's request-shape table. With a catalogue match (typed) a release is
// served in its series type's form, except that an episode or date request keeps its own form.
func chooseForms(sh shape, fs model.FormSet, seriesType string, typed bool) []model.FormSet {
	if fs == 0 {
		return []model.FormSet{0}
	}
	if typed {
		want := model.FormStandard
		switch {
		case sh == shapeEp:
		case sh == shapeDate:
			want = model.FormDaily
		case seriesType == "daily":
			want = model.FormDaily
		}
		return []model.FormSet{pick(fs, want)}
	}
	switch sh {
	case shapeRSS:
		var all []model.FormSet
		for _, f := range formOrder {
			if fs.Has(f) {
				all = append(all, f)
			}
		}
		return all
	case shapeEp:
		return []model.FormSet{pick(fs, model.FormStandard)}
	case shapeDate:
		return []model.FormSet{pick(fs, model.FormDaily)}
	case shapeSeason:
		return []model.FormSet{pick(fs, model.FormPack, model.FormStandard)}
	case shapeYear:
		return []model.FormSet{pick(fs, model.FormDaily, model.FormStandard)}
	default:
		return []model.FormSet{pick(fs)}
	}
}
