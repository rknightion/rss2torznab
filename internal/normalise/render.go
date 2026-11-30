package normalise

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rknightion/rss2torznab/internal/model"
)

var formOrder = []model.FormSet{model.FormStandard, model.FormDaily, model.FormPack, model.FormOneOff}

// Ordered lists the forms in fs in render order: standard, daily, pack, one-off.
func Ordered(fs model.FormSet) []model.FormSet {
	var out []model.FormSet
	for _, f := range formOrder {
		if fs.Has(f) {
			out = append(out, f)
		}
	}
	return out
}

// FormName names a single form, or returns "" for anything else.
func FormName(f model.FormSet) string {
	switch f {
	case model.FormStandard:
		return "standard"
	case model.FormDaily:
		return "daily"
	case model.FormPack:
		return "pack"
	case model.FormOneOff:
		return "one-off"
	}
	return ""
}

// renderName turns a series name into dot-separated words: diacritics removed, "&" to "and",
// apostrophes and full stops dropped, other punctuation a separator. Case is kept.
func renderName(s string) string {
	s = stripDiacritics(s)
	var words []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case r == '&':
			flush()
			words = append(words, "and")
		case r == '.' || isApostrophe(r):
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9':
			cur.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return strings.Join(words, ".")
}

// onlyAlnum keeps ASCII letters and digits.
func onlyAlnum(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func episodeToken(p Parsed) (string, bool) {
	if p.Season == nil || p.EpisodeFrom == nil {
		return "", false
	}
	from, to := *p.EpisodeFrom, *p.EpisodeFrom
	if p.EpisodeTo != nil && *p.EpisodeTo >= from && *p.EpisodeTo-from <= 99 {
		to = *p.EpisodeTo
	}
	var b strings.Builder
	fmt.Fprintf(&b, "S%02d", *p.Season)
	for e := from; e <= to; e++ {
		fmt.Fprintf(&b, "E%02d", e)
	}
	return b.String(), true
}

// Render writes one title form: standard, daily, pack or one-off. f must be exactly one form the
// release can take. A non-empty name replaces the parsed series name (the catalogue's title, for
// name echo). The result holds only [A-Za-z0-9.-]. It returns "", false when the form is not
// available, and the caller then serves Parsed.Raw.
func Render(p Parsed, f model.FormSet, name string) (string, bool) {
	if !p.OK || f == 0 || f&(f-1) != 0 || !p.Forms.Has(f) {
		return "", false
	}
	if name == "" {
		name = p.Name
	}
	base := renderName(name)
	if base == "" {
		return "", false
	}
	parts := []string{base}
	switch f {
	case model.FormStandard:
		ep, ok := episodeToken(p)
		if !ok {
			return "", false
		}
		parts = append(parts, ep)
		parts = appendCountry(parts, p)
		parts = appendRepack(parts, p)
	case model.FormDaily:
		if p.AirDate == nil {
			return "", false
		}
		d := p.AirDate
		parts = append(parts, fmt.Sprintf("%04d", d.Year), fmt.Sprintf("%02d", d.Month), fmt.Sprintf("%02d", d.Day))
		parts = appendCountry(parts, p)
		parts = appendRepack(parts, p)
	case model.FormPack:
		if p.Season == nil {
			return "", false
		}
		parts = append(parts, fmt.Sprintf("S%02d", *p.Season))
		parts = appendCountry(parts, p)
	case model.FormOneOff:
		year := 0
		switch {
		case p.Year != nil:
			year = *p.Year
		case p.AirDate != nil:
			year = p.AirDate.Year
		default:
			return "", false
		}
		if p.Part != nil {
			parts = append(parts, fmt.Sprintf("Part%d", *p.Part))
		}
		parts = append(parts, fmt.Sprintf("%04d", year))
	}
	for _, tok := range []string{sceneResolution(p.Resolution), p.Source, p.Codec} {
		if tok = onlyAlnum(strings.ReplaceAll(tok, "-", "")); tok != "" {
			if tok == "WEBDL" {
				tok = "WEB-DL"
			}
			parts = append(parts, tok)
		}
	}
	out := strings.Join(parts, ".")
	if g := onlyAlnum(p.Group); g != "" {
		out += "-" + g
	}
	return out, true
}

// sceneResolution is the resolution label to render. Sonarr cannot parse a season pack labelled with an
// unusual SD height ("S02.468p"), so any height under 720 that it does not know becomes 480p.
func sceneResolution(res string) string {
	n, err := strconv.Atoi(strings.TrimSuffix(res, "p"))
	if err != nil || n >= 720 || n == 480 || n == 540 || n == 576 {
		return res
	}
	return "480p"
}

// RenderEpisode renders a placed release in standard form as episode SxxEyy of the named series
// (an umbrella series), whatever its own forms: the name, season and episode replace its own, and
// its country, REPACK, resolution, source, codec and group are kept as the standard form keeps
// them. p is not changed. It returns "", false for an unplaced release or a name with no words.
func RenderEpisode(p Parsed, name string, season, episode int) (string, bool) {
	if !p.OK || name == "" {
		return "", false
	}
	p.Season, p.EpisodeFrom, p.EpisodeTo = &season, &episode, &episode
	p.Forms |= model.FormStandard
	return Render(p, model.FormStandard, name)
}

func appendCountry(parts []string, p Parsed) []string {
	if c := onlyAlnum(p.Country); c != "" {
		return append(parts, c)
	}
	return parts
}

func appendRepack(parts []string, p Parsed) []string {
	if p.Repack {
		return append(parts, "REPACK")
	}
	return parts
}
