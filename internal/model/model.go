// Package model holds the types shared by every rss2torznab package.
package model

import (
	"fmt"
	"time"
)

// Date is a calendar date with no time or zone. It is stored as TEXT "YYYY-MM-DD".
type Date struct{ Year, Month, Day int }

// ParseDate parses "YYYY-MM-DD".
func ParseDate(s string) (Date, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return Date{}, fmt.Errorf("parse date %q: %w", s, err)
	}
	return Date{t.Year(), int(t.Month()), t.Day()}, nil
}

// String formats the date as "YYYY-MM-DD".
func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day) }

// Valid reports whether the date names a real calendar day.
func (d Date) Valid() bool {
	t := time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC)
	return t.Year() == d.Year && int(t.Month()) == d.Month && t.Day() == d.Day
}

// Snapshot is a seeders count observed by an import source at a point in time.
type Snapshot struct {
	Seeders, Leechers, Completed int
	ObservedAt                   time.Time
}

// TVDB id sources.
const (
	TVDBSourceCatalogue = "catalogue"
	TVDBSourceImport    = "import"
)

// MaxTitleBytes is the maximum raw release title size, in UTF-8 bytes.
const MaxTitleBytes = 1024

// Release is one torrent as the cache knows it. It never holds a key, token or passkey.
type Release struct {
	TorrentID    int64
	RawTitle     string
	CategoryID   *int
	CategoryName string
	Type         string // site type, e.g. "HD1080p Pack"
	SizeBytes    int64
	Uploader     *string // nil when anonymous
	PublishedAt  time.Time
	InfoURL      string
	Freeleech    *bool // nil unless the profile trusts the labels
	DoubleUpload *bool
	Internal     *bool
	Source       string // "feed:<name>" or "import"
	FirstSeenAt  time.Time
	LastSeenAt   time.Time
	SeenCount    int
	GoneAt       *time.Time
	TVDBID       *int64
	TVDBSource   string
	TMDBID       *int64
	Infohash     *string
	Snapshot     *Snapshot
}

// FormSet is a set of title forms a release can be rendered in.
type FormSet uint8

// Title forms.
const (
	FormStandard FormSet = 1 << iota // Name.S01E02
	FormDaily                        // Name.2026.11.29
	FormPack                         // Name.S01
	FormOneOff                       // Name.2025
)

// Has reports whether every form in f is in s.
func (s FormSet) Has(f FormSet) bool { return f != 0 && s&f == f }

// Keys are the search keys derived from a release by the normaliser.
type Keys struct {
	NameFold         string // folded and space-padded: " gardeners world "
	EpisodeTitleFold string // folded and space-padded, or ""
	Country          string // upper-case country tag from brackets, or ""
	Season           *int
	EpisodeFrom      *int
	EpisodeTo        *int
	AirDate          *Date
	Year             *int
	IsPack           bool
	Forms            FormSet
	Version          int    // normalise.Version that produced these keys
	ProfileHash      string // normalise.Profile.Hash that produced these keys
}
