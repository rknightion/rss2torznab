package normalise

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/rknightion/rss2torznab/internal/config"
)

// Profile holds the site-specific title rules, built from the site configuration.
type Profile struct {
	ReleaseGroup    string
	TitleStrip      []*regexp.Regexp
	CountryTags     []string // upper case
	PartAsEpisode   bool     // render "Part N" without a season as S01E{N}
	FlagLabels      string   // "unknown", "trusted" or "swapped"
	DailyCategories []string // site category names whose undated-by-episode releases are daily only
	PackTypes       []string // site type names flagged pack in the configuration
	Hash            string   // sha256 of the fields above, stored with the keys
}

// ProfileFromConfig builds a Profile and its hash from the site configuration.
func ProfileFromConfig(site config.Site) (Profile, error) {
	p := Profile{
		ReleaseGroup:    site.ReleaseGroup,
		PartAsEpisode:   site.PartAsEpisode,
		FlagLabels:      site.FlagLabels,
		DailyCategories: append([]string(nil), site.DailyCategories...),
	}
	for i, expr := range site.TitleStrip {
		re, err := regexp.Compile(expr)
		if err != nil {
			return Profile{}, fmt.Errorf("site.title_strip[%d]: %w", i, err)
		}
		p.TitleStrip = append(p.TitleStrip, re)
	}
	for _, c := range site.CountryTags {
		if c = strings.ToUpper(strings.TrimSpace(c)); c != "" {
			p.CountryTags = append(p.CountryTags, c)
		}
	}
	for _, t := range site.Types {
		if t.Pack {
			p.PackTypes = append(p.PackTypes, strings.TrimSpace(t.Name))
		}
	}
	p.Hash = p.hash()
	return p, nil
}

// hash digests every field with length prefixes, so no two profiles share an encoding.
func (p Profile) hash() string {
	h := sha256.New()
	put := func(s string) { fmt.Fprintf(h, "%d:%s;", len(s), s) }
	put(p.ReleaseGroup)
	put(strconv.Itoa(len(p.TitleStrip)))
	for _, re := range p.TitleStrip {
		put(re.String())
	}
	put(strconv.Itoa(len(p.CountryTags)))
	for _, c := range p.CountryTags {
		put(c)
	}
	put(strconv.FormatBool(p.PartAsEpisode))
	put(p.FlagLabels)
	put(strconv.Itoa(len(p.DailyCategories)))
	for _, c := range p.DailyCategories {
		put(strings.ToLower(c))
	}
	put(strconv.Itoa(len(p.PackTypes)))
	for _, t := range p.PackTypes {
		put(strings.ToLower(t))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (p Profile) hasCountry(code string) bool {
	for _, c := range p.CountryTags {
		if strings.EqualFold(c, code) {
			return true
		}
	}
	return false
}

// isPackType reports whether the site type is flagged as a season-pack type in the configuration.
func (p Profile) isPackType(name string) bool {
	name = strings.TrimSpace(name)
	for _, t := range p.PackTypes {
		if strings.EqualFold(t, name) {
			return true
		}
	}
	return false
}

func (p Profile) isDailyCategory(name string) bool {
	for _, c := range p.DailyCategories {
		if strings.EqualFold(c, name) {
			return true
		}
	}
	return false
}
