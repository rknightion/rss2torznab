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
	// MatchSeriesType matches a release to exactly one series by name, year and country rules.
	MatchSeriesType(k model.Keys) (seriesType string, title string, ok bool)
}

// Store is the part of the store that search uses.
type Store interface {
	Search(ctx context.Context, q store.SearchQuery) ([]store.Hit, error)
	Latest(ctx context.Context, f store.Filter, n int) ([]store.Hit, error)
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
}

// FormName is the form query value of the item's download URL.
func (i Item) FormName() string {
	switch i.Form {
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

var formOrder = []model.FormSet{model.FormStandard, model.FormDaily, model.FormPack, model.FormOneOff}

// GUID is stable across polls and normaliser versions: the release's first form has the plain guid
// and each other form of the same release a suffix.
func (i Item) GUID() string {
	g := fmt.Sprintf("rss2torznab-%d", i.Release.TorrentID)
	if i.Form == 0 || i.Form == firstForm(i.Keys.Forms) {
		return g
	}
	return g + "-" + i.FormName()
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
}

// New builds a Searcher. cat may be nil.
func New(st Store, fold Folder, rend Renderer, cat Catalogue, opts Options) *Searcher {
	opts.TypeCategories = maps.Clone(opts.TypeCategories)
	return &Searcher{st: st, fold: fold, rend: rend, cat: cat, opts: opts}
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
	var items []Item
	if pl.shape == shapeRSS {
		hits, err := s.st.Latest(ctx, filter, offset+limit)
		if err != nil {
			return res, err
		}
		items = s.expand(hits, pl)
		if len(hits) < offset+limit {
			// The whole filtered store was read, so the count is exact.
			res.Total = len(items)
		} else {
			// An upper estimate: it counts a catalogue-matched twin as two items.
			total, err := s.rssTotal(ctx, filter)
			if err != nil {
				return res, err
			}
			res.Total = max(total, len(items))
		}
	} else {
		hits, err := s.st.Search(ctx, pl.q)
		if err != nil {
			return res, err
		}
		items = s.expand(hits, pl)
		res.Total = len(items)
	}
	if offset >= len(items) {
		return res, nil
	}
	res.Items = items[offset:min(len(items), offset+limit)]
	return res, nil
}

// rssTotal counts items in the whole filtered store: one per release, plus one for each extra form of
// a release that has two (standard and daily, or daily and one-off).
func (s *Searcher) rssTotal(ctx context.Context, f store.Filter) (int, error) {
	n, twins, err := s.st.CountItems(ctx, f, int(model.FormStandard|model.FormDaily))
	if err != nil {
		return 0, err
	}
	_, twins2, err := s.st.CountItems(ctx, f, int(model.FormDaily|model.FormOneOff))
	if err != nil {
		return 0, err
	}
	return n + twins + twins2, nil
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
		q.Tokens = toks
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

// expand turns hits into items in order: each release's forms in a fixed order.
func (s *Searcher) expand(hits []store.Hit, pl plan) []Item {
	items := make([]Item, 0, len(hits))
	for _, h := range hits {
		if !s.acceptTVDB(h, pl) {
			continue
		}
		items = append(items, s.itemsFor(h, pl)...)
	}
	return items
}

// acceptTVDB applies the catalogue's country rule to name matches in an id search: a country-tagged
// release matches only a catalogue title that carries its country code, and any other release needs
// an exact title. A release whose stored TVDB id is the request's always matches.
func (s *Searcher) acceptTVDB(h store.Hit, pl plan) bool {
	if pl.tvdb == nil || pl.titles == nil {
		return true
	}
	if h.Release.TVDBID != nil && *h.Release.TVDBID == *pl.tvdb {
		return true
	}
	want := pad(h.Keys.NameFold)
	if h.Keys.Country != "" {
		want = pad(strings.TrimSpace(h.Keys.NameFold) + " " + strings.ToLower(h.Keys.Country))
	}
	return pl.titles[want]
}

func (s *Searcher) itemsFor(h store.Hit, pl plan) []Item {
	var seriesType, echo string
	typed := false
	if s.cat != nil {
		if st, title, ok := s.cat.MatchSeriesType(h.Keys); ok {
			seriesType, echo, typed = st, title, true
		} else if pl.tvdb != nil {
			if st := s.cat.SeriesType(*pl.tvdb); st != "" {
				seriesType, typed = st, true
			}
		}
	}
	forms := chooseForms(pl.shape, h.Keys.Forms, seriesType, typed)
	out := make([]Item, 0, len(forms))
	for _, f := range forms {
		it := Item{Release: h.Release, Keys: h.Keys, Form: f, Title: h.Release.RawTitle}
		if f != 0 {
			if t, ok := s.rend.Render(h.Release, h.Keys, f, echo); ok {
				it.Title = t
			} else {
				it.Form = 0
			}
		}
		out = append(out, it)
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
