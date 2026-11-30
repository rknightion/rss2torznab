package catalogue

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/store"
)

// An umbrella series is a TVDB series whose episodes are separate programmes, such as a channel's
// documentaries strand numbered by year, or that TVDB numbers differently from the broadcaster. Releases
// carry the programme's own name, alone or after the series' name, so they are matched to an episode by
// air date and episode title instead of by number.

// A release dated from windowBefore days before an episode's air date to windowAfter days after it
// can be that episode.
const (
	windowBefore = 1
	windowAfter  = 2
)

// stopWords are left out of a release's significant name words.
var stopWords = map[string]bool{
	"the": true, "a": true, "an": true, "of": true, "and": true, "in": true, "on": true, "at": true, "to": true,
	"for": true, "with": true, "from": true, "by": true, "is": true, "are": true, "my": true, "our": true,
	"your": true, "his": true, "her": true, "their": true, "its": true, "s": true,
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// significant returns the distinct significant words of a folded name: stop words and words of
// under three characters that are not numbers are dropped.
func significant(fold string) []string {
	var out []string
	for _, w := range strings.Fields(fold) {
		if stopWords[w] || (len(w) < 3 && !allDigits(w)) || slices.Contains(out, w) {
			continue
		}
		out = append(out, w)
	}
	return out
}

// umbrellaEp is an episode with the folded words of its full title.
type umbrellaEp struct {
	ep    store.UmbrellaEpisode
	words map[string]bool
}

func newUmbrellaEp(e store.UmbrellaEpisode) umbrellaEp {
	words := map[string]bool{}
	for _, w := range strings.Fields(normalise.Fold(e.Title)) {
		words[w] = true
	}
	return umbrellaEp{ep: e, words: words}
}

// dayNumber counts days since the Unix epoch.
func dayNumber(d model.Date) int64 {
	return time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// matchEpisode applies the matching rules to a release's significant words and date. The number is how
// many words the best episode matched.
func matchEpisode(words []string, date model.Date, eps []umbrellaEp) (store.UmbrellaEpisode, int, bool) {
	if len(words) < 2 {
		return store.UmbrellaEpisode{}, 0, false
	}
	day := dayNumber(date)
	best, bestN, tie := -1, 0, false
	for i, e := range eps {
		if diff := day - dayNumber(e.ep.AirDate); diff < -windowBefore || diff > windowAfter {
			continue
		}
		n := 0
		for _, w := range words {
			if e.words[w] {
				n++
			}
		}
		if 3*n < 2*len(words) {
			continue
		}
		switch {
		case n > bestN:
			best, bestN, tie = i, n, false
		case n == bestN:
			tie = true
		}
	}
	if best < 0 || tie {
		return store.UmbrellaEpisode{}, bestN, false
	}
	return eps[best].ep, bestN, true
}

// MatchEpisode finds the umbrella episode a release belongs to. nameFold is the release's folded
// name and date its air date, or the UTC date it was published when it has none. The release
// matches an episode when its date is from one day before to two days after the episode's air
// date, it has at least two significant name words, and at least two thirds of them are words of
// the episode's full title. Among several matches the one with the most matched words wins; a tie
// is no match.
func MatchEpisode(nameFold string, date model.Date, eps []store.UmbrellaEpisode) (store.UmbrellaEpisode, bool) {
	ue := make([]umbrellaEp, len(eps))
	for i, e := range eps {
		ue[i] = newUmbrellaEp(e)
	}
	e, _, ok := matchEpisode(significant(nameFold), date, ue)
	return e, ok
}

// NewUmbrellaMatcher is NewMatcher that also indexes the episodes of the umbrella series. An id in
// umbrella that is not in series is ignored, and so are episodes of series not in umbrella.
func NewUmbrellaMatcher(series []store.Series, umbrella []int64, episodes []store.UmbrellaEpisode) *Matcher {
	m := NewMatcher(series)
	m.umbrella = map[int64]bool{}
	m.umbByDay = map[int64][]umbrellaEp{}
	m.umbList = map[int64][]store.UmbrellaEpisode{}
	for _, id := range umbrella {
		if m.byID[id] != nil {
			m.umbrella[id] = true
		}
	}
	for _, e := range episodes {
		if !m.umbrella[e.TVDBID] || !e.AirDate.Valid() {
			continue
		}
		d := dayNumber(e.AirDate)
		m.umbByDay[d] = append(m.umbByDay[d], newUmbrellaEp(e))
		m.umbList[e.TVDBID] = append(m.umbList[e.TVDBID], e)
		if !m.umbSpan || d < dayNumber(m.umbFrom) {
			m.umbFrom = e.AirDate
		}
		if !m.umbSpan || d > dayNumber(m.umbTo) {
			m.umbTo = e.AirDate
		}
		m.umbSpan = true
	}
	for _, l := range m.umbList {
		slices.SortFunc(l, func(a, b store.UmbrellaEpisode) int {
			return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Episode, b.Episode))
		})
	}
	return m
}

// UmbrellaName returns the Sonarr title of an umbrella series.
func (m *Matcher) UmbrellaName(tvdbID int64) (string, bool) {
	if m == nil || !m.umbrella[tvdbID] {
		return "", false
	}
	return m.byID[tvdbID].series.Title, true
}

// UmbrellaByTitle resolves a query to the one umbrella series that has it, folded, as its title or
// an alternate title (a scene alias).
func (m *Matcher) UmbrellaByTitle(q string) (int64, bool) {
	if m == nil || len(m.umbrella) == 0 {
		return 0, false
	}
	f := normalise.Fold(q)
	if f == "" {
		return 0, false
	}
	var found []int64
	for _, id := range m.exact[" "+f+" "] {
		if m.umbrella[id] {
			found = append(found, id)
		}
	}
	if len(found) != 1 {
		return 0, false
	}
	return found[0], true
}

// UmbrellaEpisodes returns the episodes of an umbrella series that Sonarr searches for in a season: its
// scene season when it has one.
func (m *Matcher) UmbrellaEpisodes(tvdbID int64, season int) []store.UmbrellaEpisode {
	if m == nil {
		return nil
	}
	var out []store.UmbrellaEpisode
	for _, e := range m.umbList[tvdbID] {
		if s, _ := e.Numbers(); s == season {
			out = append(out, e)
		}
	}
	return out
}

// UmbrellaSpan returns the first and last air dates of every umbrella episode. ok is false when
// there are none.
func (m *Matcher) UmbrellaSpan() (from, to model.Date, ok bool) {
	if m == nil || !m.umbSpan {
		return model.Date{}, model.Date{}, false
	}
	return m.umbFrom, m.umbTo, true
}

var (
	// rePart reads a part number in folded text: "part 2", "pt2", "pt 1 of 2", "pt 1of2".
	rePart = regexp.MustCompile(`\b(?:part|pt)\s*(\d{1,2})(?:\s*of\s*\d{1,2})?\b`)
	// reEpPart reads the part number TVDB puts at the end of a title: "The Ambush (2)".
	reEpPart = regexp.MustCompile(`\((\d{1,2})\)\s*$`)
)

func partOf(re *regexp.Regexp, s string) string {
	if g := re.FindStringSubmatch(s); g != nil {
		return strings.TrimLeft(g[1], "0")
	}
	return ""
}

// strand finds the umbrella series a release is named after, for strands whose releases carry the
// series' own name ("Panorama - Title", "Panorama: Title"): the longest leading run of the name's
// words that is a catalogue title must be that of one umbrella series. rest is the remaining words.
func (m *Matcher) strand(k model.Keys) (id int64, rest string, ok bool) {
	words := strings.Fields(k.NameFold)
	for n := len(words); n > 0; n-- {
		ids := m.exact[" "+strings.Join(words[:n], " ")+" "]
		if len(ids) == 0 {
			continue
		}
		if len(ids) != 1 || !m.umbrella[ids[0]] {
			return 0, "", false
		}
		return ids[0], strings.Join(words[n:], " "), true
	}
	return 0, "", false
}

// IsStrand reports whether a release is named after an umbrella series. Such a release's own season
// and episode numbers are the broadcaster's, not TVDB's, so they must not be served.
func (m *Matcher) IsStrand(h store.Hit) bool {
	if m == nil || len(m.umbrella) == 0 {
		return false
	}
	if id := h.Release.TVDBID; id != nil && !m.umbrella[*id] {
		return false
	}
	_, _, ok := m.strand(h.Keys)
	return ok
}

// releaseDate is the release's air date, or the UTC date it was published.
func releaseDate(h store.Hit) model.Date {
	if h.Keys.AirDate != nil {
		return *h.Keys.AirDate
	}
	p := h.Release.PublishedAt.UTC()
	return model.Date{Year: p.Year(), Month: int(p.Month()), Day: p.Day()}
}

// matchStrand finds the episode of series id that a release named after it is. An episode fits when
// at least two thirds of the release's remaining words are in its title and their part numbers do not
// differ. One aired on the release's own date wins, and needs no title words; without an air date, or
// within the window around it, the release must have some. A tie is no match.
func (m *Matcher) matchStrand(h store.Hit, id int64, rest string) (store.UmbrellaEpisode, bool) {
	if h.Keys.IsPack {
		return store.UmbrellaEpisode{}, false
	}
	part := partOf(rePart, normalise.Fold(h.Release.RawTitle))
	words := significant(rePart.ReplaceAllString(rest+" "+h.Keys.EpisodeTitleFold, " "))
	day := dayNumber(releaseDate(h))
	pick := func(days []int64) (store.UmbrellaEpisode, bool) {
		var best store.UmbrellaEpisode
		bestN, tie := -1, false
		for _, d := range days {
			for _, c := range m.umbByDay[d] {
				if c.ep.TVDBID != id {
					continue
				}
				if p := partOf(reEpPart, c.ep.Title); p != "" && part != "" && p != part {
					continue
				}
				n := 0
				for _, w := range words {
					if c.words[w] {
						n++
					}
				}
				if 3*n < 2*len(words) {
					continue
				}
				switch {
				case n > bestN:
					best, bestN, tie = c.ep, n, false
				case n == bestN:
					tie = true
				}
			}
		}
		return best, bestN >= 0 && !tie
	}
	if h.Keys.AirDate != nil {
		if e, ok := pick([]int64{day}); ok {
			return e, true
		}
	}
	if len(words) == 0 {
		return store.UmbrellaEpisode{}, false
	}
	var days []int64
	for d := day - windowAfter; d <= day+windowBefore; d++ {
		days = append(days, d)
	}
	return pick(days)
}

// MatchUmbrella finds the umbrella episodes a stored release is. A release named after an umbrella
// series is matched to that series alone (see matchStrand); any other is matched by its name (see
// MatchEpisode). Two strands can list the same programme, so each series with the best match gives
// one episode. A release that carries another series' TVDB id, or that is an exact catalogue match for
// a series that is not an umbrella series, is never an umbrella episode.
func (m *Matcher) MatchUmbrella(h store.Hit) []store.UmbrellaEpisode {
	if m == nil || len(m.umbByDay) == 0 {
		return nil
	}
	if id := h.Release.TVDBID; id != nil && !m.umbrella[*id] {
		return nil
	}
	if se, ok := m.Match(h.Keys); ok && !m.umbrella[se.TVDBID] {
		return nil
	}
	if id, rest, ok := m.strand(h.Keys); ok {
		if e, ok := m.matchStrand(h, id, rest); ok {
			return []store.UmbrellaEpisode{e}
		}
		return nil
	}
	date := releaseDate(h)
	if h.Keys.IsPack || (h.Keys.Year != nil && *h.Keys.Year != date.Year) {
		return nil // several programmes, or one made in another year and published near the air date
	}
	day := dayNumber(date)
	bySeries := map[int64][]umbrellaEp{}
	for d := day - windowAfter; d <= day+windowBefore; d++ {
		for _, c := range m.umbByDay[d] {
			// A release that already carries an umbrella id keeps it: only that series' episodes compete.
			if id := h.Release.TVDBID; id != nil && c.ep.TVDBID != *id {
				continue
			}
			bySeries[c.ep.TVDBID] = append(bySeries[c.ep.TVDBID], c)
		}
	}
	out := matchAcross(significant(h.Keys.NameFold), date, bySeries)
	if len(out) == 0 {
		// "Name - Subtitle", where the series lists the whole as one title.
		out = matchAcross(significant(h.Keys.NameFold+" "+h.Keys.EpisodeTitleFold), date, bySeries)
	}
	return out
}

// matchAcross matches a release to each series and keeps the series with the most matched words.
func matchAcross(words []string, date model.Date, bySeries map[int64][]umbrellaEp) []store.UmbrellaEpisode {
	var out []store.UmbrellaEpisode
	bestN := 0
	for _, eps := range bySeries {
		e, n, ok := matchEpisode(words, date, eps)
		switch {
		case n > bestN && ok:
			out, bestN = []store.UmbrellaEpisode{e}, n
		case n == bestN && ok:
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b store.UmbrellaEpisode) int { return cmp.Compare(a.TVDBID, b.TVDBID) })
	return out
}

// WithUmbrella sets the TVDB ids of the umbrella series, whose episodes each refresh also reads. Call
// it before Load and Run.
func (c *Catalogue) WithUmbrella(ids []int64) *Catalogue {
	c.umbrella = slices.Clone(ids)
	return c
}

type sonarrEpisode struct {
	SeasonNumber  int    `json:"seasonNumber"`
	EpisodeNumber int    `json:"episodeNumber"`
	Title         string `json:"title"`
	SceneSeason   *int   `json:"sceneSeasonNumber"`
	SceneEpisode  *int   `json:"sceneEpisodeNumber"`
	AirDate       string `json:"airDate"`
}

// fetchUmbrella reads the episodes of every configured umbrella series in the series list. An
// episode with no air date is left out.
func (c *Catalogue) fetchUmbrella(ctx context.Context, raw []sonarrSeries) ([]store.UmbrellaEpisode, error) {
	var out []store.UmbrellaEpisode
	for _, s := range raw {
		if s.TVDBID <= 0 || s.ID <= 0 || !slices.Contains(c.umbrella, s.TVDBID) {
			continue
		}
		var eps []sonarrEpisode
		if err := c.getJSON(ctx, "episode", "/api/v3/episode?"+url.Values{"seriesId": {strconv.FormatInt(s.ID, 10)}}.Encode(), &eps); err != nil {
			return nil, fmt.Errorf("series %d: %w", s.TVDBID, err)
		}
		for _, e := range eps {
			d, err := model.ParseDate(e.AirDate)
			if err != nil {
				continue
			}
			ue := store.UmbrellaEpisode{TVDBID: s.TVDBID, Season: e.SeasonNumber, Episode: e.EpisodeNumber, AirDate: d, Title: e.Title}
			if e.SceneSeason != nil && e.SceneEpisode != nil {
				ue.SceneSeason, ue.SceneEpisode = *e.SceneSeason, *e.SceneEpisode
			}
			out = append(out, ue)
		}
	}
	return out, nil
}
