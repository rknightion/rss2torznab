// Package normalise turns a tracker's house-style titles ("Title - episode info - date - [extras]")
// into scene-style names Sonarr parses. Parse takes a stored release apart; Render puts the parts
// back together in one of four forms.
package normalise

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rknightion/rss2torznab/internal/model"
)

// Version identifies the rules. Raise it when a change alters any Parse or Render result: stored
// keys with an older version are re-derived in the background.
const Version = 12

// Parsed is a release title taken apart. When OK is false the title could not be placed: only Raw,
// Name (the cleaned raw text, for search), Reason (why it could not be placed) and the profile
// fields are set, and the caller serves Raw.
type Parsed struct {
	Raw          string
	OK           bool
	Name         string // series name, as written
	EpisodeTitle string // text after " - ", kept for special-episode searches, never rendered
	Country      string // upper-case country tag from brackets, or ""

	Season, EpisodeFrom, EpisodeTo *int
	AirDate                        *model.Date
	Year                           *int // year in brackets, only when there is no air date
	Part                           *int // "Part N" with no season, when the profile does not turn it into an episode
	IsPack                         bool
	Repack                         bool

	Resolution string // "1080p", or "" for SD
	Source     string // HDTV, WEB-DL, WEBRip, VHSRip or DVDRip
	Codec      string // h264, x265 or XviD
	Forms      model.FormSet

	Group       string // release group, from the profile
	ProfileHash string
	// Defaulted names the fields filled from defaults or the site type: resolution, source, codec.
	Defaulted []string
	// Reason names why OK is false (empty when OK is true).
	Reason string
}

// Unplaced reason codes set on Parsed.Reason when OK is false.
const (
	ReasonTitleTooLong        = "title-too-long"
	ReasonPackPhrase          = "pack-phrase"
	ReasonNoMarker            = "no-marker"
	ReasonEmptyName           = "empty-name"
	ReasonSeriesEpisodeNoDate = "series-episode-no-date"
	ReasonNoForm              = "no-form"
)

const (
	monthAlt  = `jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?`
	techTrail = `(?:\d{3,4}p|sd|web[-. ]?dl|web[-. ]?rip|[hp]dtv|vhs[-. ]?rip|dvd[-. ]?rip|hevc|x26[45]|h\.?26[45]|avc|xvid|divx|avi|mkv|mp4|mp3|subs|hcsubs)`
)

var (
	reNote          = regexp.MustCompile(`\*+[^*]*\*+`)
	reRepackWord    = regexp.MustCompile(`(?i)\brepack\b`)
	rePackPhrase    = regexp.MustCompile(`(?i)\b(?:daily|weekly|monthly|yearly|annual)\s+pack\b`)
	reSpaces        = regexp.MustCompile(`\s+`)
	reEp            = regexp.MustCompile(`(?i)\bs(\d{1,4})e(\d{1,4})(?:(?:-e?|e)(\d{1,4}))*\b`)
	reNxM           = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{2,3})\b`)
	reSeriesEp      = regexp.MustCompile(`(?i)^\s*(?:[-–—:,]\s*)?(?:episode|ep)\.?\s*(\d{1,4})\b`)
	reSeriesN       = regexp.MustCompile(`(?i)\bseries\s+(\d{1,3})\b`)
	reSeriesBare    = regexp.MustCompile(`(?i)(\s[-–—]\sseries)(?:\s*$|\s+[-–—]|\s*[(\[]|\s+` + techTrail + `\b)`)
	reSOnly         = regexp.MustCompile(`\bS(\d{1,3})\b`)
	reParen         = regexp.MustCompile(`\(([^()\[\]]*)`)
	reParenOptClose = regexp.MustCompile(`\(([^()\[\]]*)\)?`)
	reParenStart    = regexp.MustCompile(`(?i)^\s*(?:\d|(?:` + monthAlt + `)\b)`)
	reParenDate     = regexp.MustCompile(`\([^()\[\]]*\b\d{4}\b[^()\[\]]*\)?`)
	reParenYear     = regexp.MustCompile(`\(\s*((?:19|20)\d\d)\s*\)`)
	reFourDigits    = regexp.MustCompile(`\b\d{4}\b`)
	reYear          = regexp.MustCompile(`\b((?:19|20)\d\d)\b`)
	reDayFirst      = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?[\s-]+(` + monthAlt + `)\b\.?[\s-]+(\d{4})\b`)
	reMonthFirst    = regexp.MustCompile(`(?i)\b(` + monthAlt + `)\b\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})\b`)
	reISO           = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})\b`)
	reSlash         = regexp.MustCompile(`\b(\d{1,2})/(\d{1,2})/(\d{4})\b`)
	reSeparator     = regexp.MustCompile(`\s[-–—]\s`)
	rePartOnly      = regexp.MustCompile(`(?i)^part\s+(\d{1,3})$`)
	rePartTrail     = regexp.MustCompile(`(?i)^(.*\S)\s+part\s+(\d{1,3})$`)
	reTrailTech     = regexp.MustCompile(`(?i)[\s-]+` + techTrail + `$`)
	reTechOnly      = regexp.MustCompile(`(?i)^[\s-]*(?:` + techTrail + `(?:[\s-]+|$))+$`)
	reBracket       = regexp.MustCompile(`\[([^\[\]]*)\]`)
	reRes           = regexp.MustCompile(`\b(\d{3,4})p\b`)
	reSD            = regexp.MustCompile(`\bsd\b`)
	reWebRip        = regexp.MustCompile(`\bweb[-. ]?rip\b`)
	reWebDL         = regexp.MustCompile(`\bweb[-. ]?dl\b|\bweb\b`)
	reVHS           = regexp.MustCompile(`\bvhs[-. ]?rip\b`)
	reDVD           = regexp.MustCompile(`\bdvd[-. ]?rip\b`)
	reTV            = regexp.MustCompile(`\b[hp]dtv\b`)
	reX265          = regexp.MustCompile(`\b(?:hevc|x265|h[-. ]?265)\b`)
	reX264          = regexp.MustCompile(`\b(?:x264|h[-. ]?264|avc)\b`)
	reXvid          = regexp.MustCompile(`\b(?:xvid|divx|avi)\b`)
	monthByPrefix   = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
)

type markerKind int

const (
	kindNone markerKind = iota
	kindEp
	kindSeriesN
	kindSeriesBare
	kindSeasonOnly
	kindParen
	kindBracket
)

type marker struct {
	kind       markerKind
	pos, end   int
	sub        []string // submatches of the marker, for kindEp and kindSeriesN
	hyphenMeta bool     // an attached date or year starts at end
}

// findMarker returns the place where the series name ends. An explicit episode marker (SxxEyy or
// NxMM) wins over any "Series N", "SN", " - Series", dated parenthetical or bracket earlier in the
// text ("World Series of Poker S01E01", "Agent S2 S01E01", "Name [US] S01E02"). Likewise "Series N"
// and "SN" win over a bare " - Series", dated parentheticals and brackets.
func findMarker(s string) marker {
	best := marker{kind: kindNone, pos: len(s) + 1}
	consider := func(m marker) {
		if m.pos < best.pos {
			best = m
		}
	}
	explicit := false
	if m := reEp.FindStringSubmatchIndex(s); m != nil {
		ep := marker{kind: kindEp, pos: m[0], end: m[1]}
		if i := episodeMetadata(s[m[5]:], m[1]-m[5], s[m[4]:m[5]]); i >= 0 {
			ep.end, ep.hyphenMeta = m[5]+i, true
			ep.sub = reEp.FindStringSubmatch(s[ep.pos:ep.end])
		} else {
			ep.sub = submatches(s, m)
		}
		consider(ep)
		explicit = true
	}
	if m := reNxM.FindStringSubmatchIndex(s); m != nil {
		consider(marker{kind: kindEp, pos: m[0], end: m[1], sub: append(submatches(s, m), "")})
		explicit = true
	}
	if !explicit {
		hasSeason := false
		if m := reSeriesN.FindStringSubmatchIndex(s); m != nil {
			consider(marker{kind: kindSeriesN, pos: m[0], end: m[1], sub: submatches(s, m)})
			hasSeason = true
		}
		if m := reSOnly.FindStringSubmatchIndex(s); m != nil {
			consider(marker{kind: kindSeasonOnly, pos: m[0], end: m[1], sub: submatches(s, m)})
			hasSeason = true
		}
		if !hasSeason {
			if m := reSeriesBare.FindStringSubmatchIndex(s); m != nil {
				consider(marker{kind: kindSeriesBare, pos: m[2], end: m[3]})
			}
			if pos := findParenMarker(s); pos >= 0 {
				consider(marker{kind: kindParen, pos: pos, end: pos})
			}
			if pos := strings.IndexByte(s, '['); pos >= 0 {
				consider(marker{kind: kindBracket, pos: pos, end: pos})
			}
		}
	}
	if best.kind == kindNone {
		return marker{}
	}
	return best
}

func submatches(s string, idx []int) []string {
	out := make([]string, len(idx)/2)
	for i := range out {
		if idx[2*i] >= 0 {
			out[i] = s[idx[2*i]:idx[2*i+1]]
		}
	}
	return out
}

func validEpisodeRange(from, to int) bool { return to >= from && to-from <= 99 }

// episodeMetadata finds a date or year that the episode expression started to consume as a
// bare range end. s starts after the first episode number; rangeEnd is the end of the match in s.
// A bare year loses to a valid range end, but a complete calendar date is still metadata.
func episodeMetadata(s string, rangeEnd int, firstEpisode string) int {
	if !strings.Contains(s[:rangeEnd], "-") {
		return -1
	}
	from, _ := strconv.Atoi(firstEpisode)
	end := rangeEnd
	for _, y := range reYear.FindAllStringIndex(s[:rangeEnd], -1) {
		if y[0] > 0 && s[y[0]-1] == '-' {
			to, _ := strconv.Atoi(s[y[0]:y[1]])
			if !validEpisodeRange(from, to) {
				end = y[0] - 1
				break
			}
		}
	}
	for _, d := range findDates(s) {
		if d.pos > end {
			break
		}
		if d.pos > 0 && s[d.pos-1] == '-' {
			return d.pos - 1
		}
	}
	if end < rangeEnd {
		return end
	}
	return -1
}

// findParenMarker returns the offset of the first "(" that opens a date or year.
func findParenMarker(s string) int {
	for _, m := range reParen.FindAllStringSubmatchIndex(s, -1) {
		if isDatedParen(s[m[2]:m[3]]) {
			return m[0]
		}
	}
	return -1
}

func isDatedParen(content string) bool {
	return reParenStart.MatchString(content) && reFourDigits.MatchString(content)
}

// foldNameYear turns a bracketed year that sits before an episode marker ("Name (2024) S02E03")
// into a plain word of the series name, so the marker that follows is still parsed. A bracketed
// year with no later episode marker is left alone: it is the release year of a one-off.
func foldNameYear(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range reParenYear.FindAllStringSubmatchIndex(s, -1) {
		mk := findMarker(s[m[1]:])
		if mk.kind != kindEp && mk.kind != kindSeriesN && mk.kind != kindSeasonOnly {
			continue
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(s[m[2]:m[3]])
		last = m[1]
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// splitDatedNameYear separates a series year and any subtitle before a later calendar date.
// Keep the date's opening bracket or parenthesis, and any preceding bracketed tags, in the tail.
func splitDatedNameYear(s string) (year, subtitle, tail string) {
	y := reParenYear.FindStringSubmatchIndex(s)
	if y == nil || y[0] != 0 {
		return "", "", s
	}
	after := s[y[1]:]
	dates := findDates(after)
	if len(dates) == 0 {
		return "", "", s
	}
	end := dates[0].pos
	if i := strings.LastIndexAny(after[:end], "()"); i >= 0 && after[i] == '(' {
		end = i
	}
	if i := strings.LastIndexAny(after[:end], "[]"); i >= 0 && after[i] == '[' {
		end = i
	}
	subtitle, tail = after[:end], after[end:]
	if tags := reBracket.FindAllString(subtitle, -1); len(tags) > 0 {
		subtitle = reSpaces.ReplaceAllString(reBracket.ReplaceAllString(subtitle, " "), " ")
		tail = strings.Join(tags, " ") + " " + tail
	}
	return s[y[2]:y[3]], subtitle, tail
}

// stripNotes removes "*...*" notes and reports whether one of them said REPACK.
func stripNotes(s string) (string, bool) {
	repack := false
	for _, n := range reNote.FindAllString(s, -1) {
		if reRepackWord.MatchString(n) {
			repack = true
		}
	}
	s = reNote.ReplaceAllString(s, " ")
	return strings.ReplaceAll(s, "*", " "), repack
}

// stripLeadingTags takes complete metadata groups before the name without requiring a later marker.
func stripLeadingTags(s string) (rest, moved string) {
	var tags []string
	for len(s) > 0 {
		var end int
		switch s[0] {
		case '[':
			if m := reBracket.FindStringIndex(s); m != nil && m[0] == 0 {
				end = m[1]
			}
		case '(':
			if m := reParenOptClose.FindStringSubmatchIndex(s); m != nil && m[0] == 0 &&
				s[m[1]-1] == ')' && isDatedParen(s[m[2]:m[3]]) {
				end = m[1]
			}
		}
		if end == 0 {
			break
		}
		tags = append(tags, s[:end])
		s = strings.TrimLeft(s[end:], nameTrim)
	}
	return s, strings.Join(tags, " ")
}

// stripHeadTags removes bracketed tags and dated parentheticals that sit before an episode or
// season marker, returning them so country tags, air dates and tech extras are still parsed
// without polluting the series name. Non-date parentheticals are left in head.
func stripHeadTags(head string) (cleanHead, moved string) {
	tags := reBracket.FindAllString(head, -1)
	head = reBracket.ReplaceAllString(head, " ")

	var b strings.Builder
	last := 0
	for _, m := range reParenOptClose.FindAllStringSubmatchIndex(head, -1) {
		content := head[m[2]:m[3]]
		if !isDatedParen(content) {
			continue
		}
		b.WriteString(head[last:m[0]])
		b.WriteByte(' ')
		tags = append(tags, "("+strings.TrimSpace(content)+")")
		last = m[1]
	}
	if last > 0 {
		b.WriteString(head[last:])
		head = b.String()
	}
	return reSpaces.ReplaceAllString(head, " "), strings.Join(tags, " ")
}

// stripTrailingTech removes trailing resolution, source, codec and container words from s and
// returns them, so they still count as extras.
func stripTrailingTech(s string) (rest, moved string) {
	for {
		loc := reTrailTech.FindStringIndex(s)
		if loc == nil {
			return s, moved
		}
		moved += " " + s[loc[0]:]
		s = s[:loc[0]]
	}
}

const nameTrim = " \t-:,;–—"

type datePos struct {
	pos  int
	date model.Date
}

// findDates returns every valid calendar date in s, in order.
func findDates(s string) []datePos {
	var found []datePos
	add := func(pos, y, mo, d int) {
		if dt := (model.Date{Year: y, Month: mo, Day: d}); dt.Valid() {
			found = append(found, datePos{pos, dt})
		}
	}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	month := func(x string) int { return monthByPrefix[strings.ToLower(x[:3])] }
	for _, m := range reDayFirst.FindAllStringSubmatchIndex(s, -1) {
		g := submatches(s, m)
		add(m[0], atoi(g[3]), month(g[2]), atoi(g[1]))
	}
	for _, m := range reMonthFirst.FindAllStringSubmatchIndex(s, -1) {
		g := submatches(s, m)
		add(m[0], atoi(g[3]), month(g[1]), atoi(g[2]))
	}
	for _, m := range reISO.FindAllStringSubmatchIndex(s, -1) {
		g := submatches(s, m)
		add(m[0], atoi(g[1]), atoi(g[2]), atoi(g[3]))
	}
	for _, m := range reSlash.FindAllStringSubmatchIndex(s, -1) {
		g := submatches(s, m)
		add(m[0], atoi(g[3]), atoi(g[2]), atoi(g[1]))
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	return found
}

func intPtr(n int) *int { return &n }

// namesEpisode reports whether s, after trimming, holds anything but technical words: a remainder of
// only resolution, source, codec and container words names no episode.
func namesEpisode(s string) bool {
	s = strings.Trim(s, nameTrim)
	return s != "" && !reTechOnly.MatchString(s)
}

// Parse takes a stored release apart under the site profile.
func Parse(r model.Release, p Profile) Parsed {
	base := Parsed{Raw: r.RawTitle, Group: p.ReleaseGroup, ProfileHash: p.Hash}
	s := r.RawTitle
	if len(s) > model.MaxTitleBytes {
		base.Name, base.Reason = s, ReasonTitleTooLong
		return base
	}
	for _, re := range p.TitleStrip {
		if re != nil {
			s = re.ReplaceAllString(s, "")
		}
	}
	unplaced := base
	unplaced.Name = strings.TrimSpace(s)
	fail := func(reason string) Parsed {
		out := unplaced
		out.Reason = reason
		return out
	}

	s, repack := stripNotes(s)
	s = strings.TrimSpace(reSpaces.ReplaceAllString(s, " "))
	if rePackPhrase.MatchString(s) {
		return fail(ReasonPackPhrase)
	}
	s, leadingTags := stripLeadingTags(s)
	if s == "" && leadingTags != "" {
		return fail(ReasonEmptyName)
	}
	s = foldNameYear(s)
	m := findMarker(s)
	if m.kind == kindNone {
		if leadingTags == "" {
			return fail(ReasonNoMarker)
		}
		m.pos = len(s)
	}

	out := base
	out.Repack = repack
	var epTitle, extras, tail, seriesYear string
	head := s[:m.pos]
	epLike := m.kind == kindEp || m.kind == kindSeriesN || m.kind == kindSeasonOnly || m.kind == kindSeriesBare
	seriesMarked, hasTitle := false, false
	switch m.kind {
	case kindEp:
		season, _ := strconv.Atoi(m.sub[1])
		from, _ := strconv.Atoi(m.sub[2])
		to := from
		if m.sub[3] != "" {
			to, _ = strconv.Atoi(m.sub[3])
		}
		if !validEpisodeRange(from, to) {
			to = from
		}
		out.Season, out.EpisodeFrom, out.EpisodeTo = intPtr(season), intPtr(from), intPtr(to)
	case kindSeriesN, kindSeasonOnly:
		n, _ := strconv.Atoi(m.sub[1])
		out.Season, seriesMarked = intPtr(n), true
	}
	var bareYear *int
	switch {
	case m.hyphenMeta:
		tail = s[m.end:]
		if y := reYear.FindStringSubmatchIndex(tail); y != nil && y[0] == 1 {
			n, _ := strconv.Atoi(tail[y[2]:y[3]])
			bareYear = intPtr(n)
		}
	case epLike:
		rest := s[m.end:]
		if seriesMarked {
			// "Series 2 Episode 3" is an episode, not a pack.
			if g := reSeriesEp.FindStringSubmatchIndex(rest); g != nil {
				ep, _ := strconv.Atoi(rest[g[2]:g[3]])
				out.EpisodeFrom, out.EpisodeTo = intPtr(ep), intPtr(ep)
				rest = rest[g[1]:]
			}
		}
		b := len(rest)
		if i := findParenMarker(rest); i >= 0 {
			b = i
		}
		if i := strings.IndexByte(rest, '['); i >= 0 && i < b {
			b = i
		}
		mid := strings.TrimSpace(rest[:b])
		tail = rest[b:]
		if strings.HasPrefix(mid, "-") || strings.HasPrefix(mid, "–") || strings.HasPrefix(mid, "—") {
			var moved string
			epTitle, moved = stripTrailingTech(strings.Trim(mid, nameTrim))
			extras += moved
			hasTitle = namesEpisode(epTitle)
		} else {
			extras += " " + mid
			residue, _ := stripTrailingTech(mid)
			hasTitle = namesEpisode(residue)
		}
	default:
		tail = s[m.pos:]
		if m.kind == kindParen && m.pos > 0 {
			var title, moved string
			seriesYear, title, tail = splitDatedNameYear(tail)
			epTitle, moved = stripTrailingTech(strings.TrimRight(title, nameTrim))
			epTitle = strings.Trim(epTitle, nameTrim)
			extras += moved
		}
	}

	if m.kind == kindEp || m.kind == kindSeriesN || m.kind == kindSeasonOnly {
		var headTags string
		head, headTags = stripHeadTags(head)
		if headTags != "" {
			tail = strings.TrimSpace(headTags + " " + tail)
		}
	}
	if leadingTags != "" {
		tail = strings.TrimSpace(leadingTags + " " + tail)
	}

	head, moved := stripTrailingTech(strings.TrimSpace(head))
	extras += moved
	name := strings.Trim(head, nameTrim)
	if !epLike {
		if seriesYear != "" && name != "" {
			name += " " + seriesYear
		} else if loc := reSeparator.FindStringIndex(name); loc != nil && loc[0] > 0 {
			name, epTitle = strings.TrimSpace(name[:loc[0]]), strings.TrimSpace(name[loc[1]:])
		}
		if g := rePartOnly.FindStringSubmatch(epTitle); g != nil {
			n, _ := strconv.Atoi(g[1])
			out.Part, epTitle = intPtr(n), ""
		} else if g := rePartTrail.FindStringSubmatch(name); g != nil && epTitle == "" {
			n, _ := strconv.Atoi(g[2])
			name, out.Part = strings.TrimSpace(g[1]), intPtr(n)
		}
	}
	if Fold(name) == "" || renderName(name) == "" {
		return fail(ReasonEmptyName)
	}
	out.Name, out.EpisodeTitle = name, epTitle

	// Dates and year.
	dates := findDates(tail)
	switch {
	case len(dates) == 1:
		d := dates[0].date
		out.AirDate = &d
	case len(dates) > 1:
		out.Year = intPtr(dates[len(dates)-1].date.Year)
	case bareYear != nil:
		out.Year = bareYear
	default:
		for _, g := range reParen.FindAllStringSubmatch(tail, -1) {
			if y := reYear.FindStringSubmatch(g[1]); y != nil {
				n, _ := strconv.Atoi(y[1])
				out.Year = intPtr(n)
				break
			}
		}
	}

	// Extras: country, resolution, source, codec, REPACK.
	for _, g := range reBracket.FindAllStringSubmatch(tail, -1) {
		if c := strings.TrimSpace(g[1]); p.hasCountry(c) {
			out.Country = strings.ToUpper(c)
			break
		}
	}
	tech := strings.ToLower(reParenDate.ReplaceAllString(tail, " ") + " " + extras)
	if reRepackWord.MatchString(tech) {
		out.Repack = true
	}
	out.applyTech(tech, r.Type)

	// A "Series N" or "SN" title is a season pack only in a pack site type, or when nothing after
	// the marker names an episode: no episode number, no episode title and no single air date.
	// Anything else is one episode of that series. Its season is dropped (the episode is unknown) and
	// it is served by air date, or left unplaced.
	if seriesMarked && out.EpisodeFrom == nil {
		switch {
		case p.isPackType(r.Type) || (!hasTitle && out.AirDate == nil):
			out.IsPack = true
		case out.AirDate != nil:
			out.Season = nil
		default:
			return fail(ReasonSeriesEpisodeNoDate)
		}
	}

	// Forms.
	if out.Part != nil && p.PartAsEpisode && out.Season == nil {
		out.Season, out.EpisodeFrom, out.EpisodeTo = intPtr(1), intPtr(*out.Part), intPtr(*out.Part)
		out.Part = nil
	}
	switch {
	case out.Season != nil && out.EpisodeFrom != nil:
		out.Forms = model.FormStandard
		if out.AirDate != nil {
			out.Forms |= model.FormDaily
		}
	case out.IsPack:
		out.Forms = model.FormPack
	case out.AirDate != nil:
		out.Forms = model.FormDaily
		if !p.isDailyCategory(r.CategoryName) {
			out.Forms |= model.FormOneOff
		}
	case out.Year != nil:
		out.Forms = model.FormOneOff
	}
	if out.Forms == 0 {
		return fail(ReasonNoForm)
	}
	out.OK = true
	return out
}

// applyTech reads resolution, source and codec from the lower-cased extras text, filling gaps from
// the site type and the house defaults (D13) and recording what it defaulted.
func (o *Parsed) applyTech(tech, siteType string) {
	if g := reRes.FindStringSubmatch(tech); g != nil {
		o.Resolution = g[1] + "p"
	} else if !reSD.MatchString(tech) {
		switch {
		case strings.HasPrefix(siteType, "HD2160p"):
			o.Resolution = "2160p"
		case strings.HasPrefix(siteType, "HD1080p"):
			o.Resolution = "1080p"
		case strings.HasPrefix(siteType, "HD720p"):
			o.Resolution = "720p"
		}
		if o.Resolution != "" {
			o.Defaulted = append(o.Defaulted, "resolution")
		}
	}
	switch {
	case reWebRip.MatchString(tech):
		o.Source = "WEBRip"
	case reWebDL.MatchString(tech):
		o.Source = "WEB-DL"
	case reVHS.MatchString(tech):
		o.Source = "VHSRip"
	case reDVD.MatchString(tech):
		o.Source = "DVDRip"
	case reTV.MatchString(tech):
		o.Source = "HDTV"
	default:
		o.Source = "HDTV"
		o.Defaulted = append(o.Defaulted, "source")
	}
	switch {
	case reX265.MatchString(tech):
		o.Codec = "x265"
	case reX264.MatchString(tech):
		o.Codec = "h264"
	case reXvid.MatchString(tech):
		o.Codec = "XviD"
	default:
		o.Codec = "h264"
		o.Defaulted = append(o.Defaulted, "codec")
	}
}

func copyInt(p *int) *int {
	if p == nil {
		return nil
	}
	n := *p
	return &n
}

// Keys derives the search keys. For a title that could not be placed only NameFold is set, from the
// cleaned raw text, so text search still finds it.
func (p Parsed) Keys() model.Keys {
	k := model.Keys{NameFold: pad(Fold(p.Name)), Version: Version, ProfileHash: p.ProfileHash}
	if !p.OK {
		return k
	}
	k.EpisodeTitleFold = pad(Fold(p.EpisodeTitle))
	k.Country = p.Country
	k.Season, k.EpisodeFrom, k.EpisodeTo = copyInt(p.Season), copyInt(p.EpisodeFrom), copyInt(p.EpisodeTo)
	if p.AirDate != nil {
		d := *p.AirDate
		k.AirDate = &d
	}
	k.Year = copyInt(p.Year)
	k.IsPack = p.IsPack
	k.Forms = p.Forms
	return k
}
