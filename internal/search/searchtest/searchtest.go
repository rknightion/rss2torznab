// Package searchtest holds fakes and seeding helpers shared by the search and torznab tests. It is
// not used by the service itself.
package searchtest

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/store"
)

// Fold folds text the way the real normaliser does, for the cases the tests use.
func Fold(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "&", " and ")
	s = strings.NewReplacer("'", "", "’", "", ".", "").Replace(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, s)
	w := strings.Fields(s)
	if len(w) > 1 && w[0] == "the" {
		w = w[1:]
	}
	return strings.Join(w, " ")
}

// Renderer is a fake renderer: Name.Token.1080p.HDTV.h264-GRP, with name echo kept verbatim.
type Renderer struct{}

// Render implements search.Renderer.
func (Renderer) Render(r model.Release, k model.Keys, form model.FormSet, name string) (string, bool) {
	if !k.Forms.Has(form) {
		return "", false
	}
	if name == "" {
		w := strings.Fields(k.NameFold)
		for i := range w {
			w[i] = strings.ToUpper(w[i][:1]) + w[i][1:]
		}
		name = strings.Join(w, " ")
	}
	name = strings.ReplaceAll(name, " ", ".")
	var tok string
	switch form {
	case model.FormStandard:
		tok = fmt.Sprintf("S%02dE%02d", deref(k.Season), deref(k.EpisodeFrom))
	case model.FormDaily:
		tok = fmt.Sprintf("%04d.%02d.%02d", k.AirDate.Year, k.AirDate.Month, k.AirDate.Day)
	case model.FormPack:
		tok = fmt.Sprintf("S%02d", deref(k.Season))
	case model.FormOneOff:
		tok = fmt.Sprintf("%d", deref(k.Year))
	}
	return name + "." + tok + ".1080p.HDTV.h264-GRP", true
}

// RenderEpisode implements search.EpisodeRenderer the way the real normaliser does: the series name
// with brackets dropped and words joined by dots, then SxxEyy and the fake's quality tokens.
func (Renderer) RenderEpisode(_ model.Release, k model.Keys, name string, season, episode int) (string, bool) {
	if k.Forms == 0 {
		return "", false
	}
	name = strings.Join(strings.Fields(strings.NewReplacer("(", " ", ")", " ").Replace(name)), ".")
	return fmt.Sprintf("%s.S%02dE%02d.1080p.HDTV.h264-GRP", name, season, episode), true
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// Catalogue is a fake catalogue that follows the design's matching rules for the cases the tests use.
type Catalogue struct{ Series []store.Series }

func (c Catalogue) find(id int64) *store.Series {
	for i := range c.Series {
		if c.Series[i].TVDBID == id {
			return &c.Series[i]
		}
	}
	return nil
}

// TitlesFor implements search.Catalogue.
func (c Catalogue) TitlesFor(id int64) []string {
	if s := c.find(id); s != nil {
		return s.TitlesFold
	}
	return nil
}

// SeriesType implements search.Catalogue.
func (c Catalogue) SeriesType(id int64) string {
	if s := c.find(id); s != nil {
		return s.SeriesType
	}
	return ""
}

// MatchSeriesType implements search.Catalogue: checks TVDB id first (without falling back if
// unknown to the catalogue), then unique TMDB id, then name matching.
func (c Catalogue) MatchSeriesType(r model.Release, k model.Keys) (string, string, bool) {
	if r.TVDBID != nil {
		if s := c.find(*r.TVDBID); s != nil {
			return s.SeriesType, s.Title, true
		}
		return "", "", false
	}
	if r.TMDBID != nil && *r.TMDBID > 0 {
		var hit *store.Series
		n := 0
		for i := range c.Series {
			if c.Series[i].TMDBID == *r.TMDBID {
				hit = &c.Series[i]
				n++
			}
		}
		if n == 1 {
			return hit.SeriesType, hit.Title, true
		}
	}
	want := k.NameFold
	if k.Country != "" {
		want = " " + strings.TrimSpace(k.NameFold) + " " + strings.ToLower(k.Country) + " "
	}
	var hit *store.Series
	n := 0
	for i := range c.Series {
		for _, t := range c.Series[i].TitlesFold {
			if t == want {
				hit = &c.Series[i]
				n++
				break
			}
		}
	}
	if n != 1 {
		return "", "", false
	}
	return hit.SeriesType, hit.Title, true
}

// Live adapts a real catalogue matcher to search.Catalogue and search.Umbrella. M is called on every
// lookup, so a test can swap the matcher the way a catalogue refresh does.
type Live struct{ M func() *catalogue.Matcher }

// TitlesFor implements search.Catalogue.
func (l Live) TitlesFor(id int64) []string { return l.M().TitlesFor(id) }

// SeriesType implements search.Catalogue.
func (l Live) SeriesType(id int64) string { return l.M().SeriesType(id) }

// MatchSeriesType implements search.Catalogue.
func (l Live) MatchSeriesType(r model.Release, k model.Keys) (string, string, bool) {
	s, ok := l.M().SeriesFor(r, k)
	if !ok {
		return "", "", false
	}
	return s.SeriesType, s.Title, true
}

// UmbrellaName implements search.Umbrella.
func (l Live) UmbrellaName(id int64) (string, bool) { return l.M().UmbrellaName(id) }

// UmbrellaByTitle implements search.Umbrella.
func (l Live) UmbrellaByTitle(q string) (int64, bool) { return l.M().UmbrellaByTitle(q) }

// UmbrellaEpisodes implements search.Umbrella.
func (l Live) UmbrellaEpisodes(id int64, season int) []store.UmbrellaEpisode {
	return l.M().UmbrellaEpisodes(id, season)
}

// UmbrellaSpan implements search.Umbrella.
func (l Live) UmbrellaSpan() (model.Date, model.Date, bool) { return l.M().UmbrellaSpan() }

// MatchUmbrella implements search.Umbrella.
func (l Live) MatchUmbrella(h store.Hit) []store.UmbrellaEpisode { return l.M().MatchUmbrella(h) }

// IsStrand implements search.Umbrella.
func (l Live) IsStrand(h store.Hit) bool { return l.M().IsStrand(h) }

// Spec describes one seeded release and its hand-written keys.
type Spec struct {
	ID           int64
	Name         string // folded name without padding; the raw title is derived from it
	Type         string // default HD1080p
	CatID        *int
	Pub          time.Duration // published at Base + Pub; default is ID minutes
	Season       *int
	Ep           *int
	Air          string // YYYY-MM-DD
	Year         *int
	Country      string
	Pack         bool
	Forms        model.FormSet
	EpTitle      string
	TVDB         int64 // catalogue TVDB id
	TMDB         int64 // optional TMDB id
	Imported     bool  // seed through UpsertImported with TVDB as an import id
	Gone         bool
	Freeleech    *bool
	DoubleUpload *bool
	Internal     *bool
	Snap         *model.Snapshot
	Size         int64
}

// Base is the time seeded releases are published relative to.
var Base = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

// I returns a pointer to n.
func I(n int) *int { return &n }

// Open opens a store on a temp file.
func Open(t testing.TB) *store.Store {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// Seed writes the specs with store.UpsertFeedItems (or UpsertImported) and their keys.
func Seed(t testing.TB, s *store.Store, specs ...Spec) {
	t.Helper()
	ctx := context.Background()
	keys := map[int64]model.Keys{}
	var feed, imp []model.Release
	for _, sp := range specs {
		typ := sp.Type
		if typ == "" {
			typ = "HD1080p"
		}
		pub := sp.Pub
		if pub == 0 {
			pub = time.Duration(sp.ID) * time.Minute
		}
		size := sp.Size
		if size == 0 {
			size = 1 << 30
		}
		r := model.Release{TorrentID: sp.ID, RawTitle: fmt.Sprintf("%s raw %d", sp.Name, sp.ID), CategoryID: sp.CatID,
			CategoryName: "TV", Type: typ, SizeBytes: size, PublishedAt: Base.Add(pub),
			InfoURL: fmt.Sprintf("https://tracker.example.invalid/torrents/%d", sp.ID), Freeleech: sp.Freeleech, DoubleUpload: sp.DoubleUpload, Internal: sp.Internal,
			Source: "feed:latest", FirstSeenAt: Base, LastSeenAt: Base, SeenCount: 1, Snapshot: sp.Snap}
		k := model.Keys{NameFold: " " + sp.Name + " ", Country: sp.Country, Season: sp.Season, EpisodeFrom: sp.Ep, EpisodeTo: sp.Ep,
			Year: sp.Year, IsPack: sp.Pack, Forms: sp.Forms, Version: 1, ProfileHash: "h"}
		if sp.EpTitle != "" {
			k.EpisodeTitleFold = " " + sp.EpTitle + " "
		}
		if sp.Air != "" {
			d, err := model.ParseDate(sp.Air)
			if err != nil {
				t.Fatal(err)
			}
			k.AirDate = &d
		}
		keys[sp.ID] = k
		if sp.TMDB != 0 {
			v := sp.TMDB
			r.TMDBID = &v
		}
		if sp.Imported {
			r.Source = "import"
			if sp.TVDB != 0 {
				v := sp.TVDB
				r.TVDBID, r.TVDBSource = &v, model.TVDBSourceImport
			}
			imp = append(imp, r)
		} else {
			if sp.TVDB != 0 {
				v := sp.TVDB
				r.TVDBID, r.TVDBSource = &v, model.TVDBSourceCatalogue
			}
			feed = append(feed, r)
		}
	}
	kf := func(r model.Release) model.Keys { return keys[r.TorrentID] }
	if len(feed) > 0 {
		if _, err := s.UpsertFeedItems(ctx, feed, kf); err != nil {
			t.Fatal(err)
		}
	}
	if len(imp) > 0 {
		if _, err := s.UpsertImported(ctx, imp, kf); err != nil {
			t.Fatal(err)
		}
	}
	for _, sp := range specs {
		if sp.Gone {
			if err := s.MarkGone(ctx, sp.ID, Base); err != nil {
				t.Fatal(err)
			}
		}
	}
}
