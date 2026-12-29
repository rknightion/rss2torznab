// Package adapter defines the interface between rss2torznab and one tracker site.
package adapter

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/rss2torznab/internal/model"
)

// FeedConfig names one configured feed.
type FeedConfig struct {
	Name     string
	ID       int
	Interval time.Duration
	Jitter   time.Duration
}

// MaxFeedTTL limits the delay requested by a feed.
const MaxFeedTTL = 24 * time.Hour

// FeedMeta describes one fetched feed.
type FeedMeta struct {
	TTL    time.Duration // channel ttl, 0 if absent
	Items  int           // items in this reply
	Window int           // most items the site ever returns in one reply
}

// Item is one feed entry as the adapter parsed it.
type Item struct {
	TorrentID    int64
	RawTitle     string
	CategoryName string
	Type         string
	SizeBytes    int64
	Uploader     *string
	PublishedAt  time.Time
	InfoURL      string
	Freeleech    *bool
	DoubleUpload *bool
}

// Adapter is everything site-specific. Implementations hold their own secrets and never log them.
type Adapter interface {
	FeedURL(f FeedConfig) string
	ParseFeed(body []byte) (FeedMeta, []Item, error)
	DownloadURL(torrentID int64) string
	ValidateTorrent(body []byte) (infohash string, err error)
}

// ToRelease turns a feed item into a release. cats maps site category names to ids.
func ToRelease(it Item, feed string, cats map[string]int, now time.Time) model.Release {
	r := model.Release{
		TorrentID:    it.TorrentID,
		RawTitle:     it.RawTitle,
		CategoryName: it.CategoryName,
		Type:         it.Type,
		SizeBytes:    it.SizeBytes,
		Uploader:     it.Uploader,
		PublishedAt:  it.PublishedAt.UTC(),
		InfoURL:      it.InfoURL,
		Freeleech:    it.Freeleech,
		DoubleUpload: it.DoubleUpload,
		Source:       "feed:" + feed,
		FirstSeenAt:  now,
		LastSeenAt:   now,
		SeenCount:    1,
	}
	if id, ok := cats[it.CategoryName]; ok {
		r.CategoryID = &id
	}
	return r
}

// ReleaseInfoURL keeps a site's HTTP(S) info link or builds the canonical torrent URL.
// Without an HTTP(S) site base there is no link to return.
func ReleaseInfoURL(baseURL, link string, id int64) string {
	base, err := url.Parse(baseURL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return ""
	}
	foldHost := func(host string) string {
		return strings.Map(func(r rune) rune {
			if 'A' <= r && r <= 'Z' {
				return r + ('a' - 'A')
			}
			return r
		}, host)
	}
	u, err := url.Parse(strings.TrimSpace(link))
	if err == nil && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") && foldHost(u.Host) == foldHost(base.Host) {
		return u.String()
	}
	canonical := url.URL{Scheme: base.Scheme, Host: base.Host, Path: base.Path, RawPath: base.RawPath}
	return canonical.JoinPath("torrents", url.PathEscape(strconv.FormatInt(id, 10))).String()
}

var sizeUnits = map[string]float64{
	"b": 1, "bytes": 1,
	"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40,
	"kb": 1 << 10, "mb": 1 << 20, "gb": 1 << 30, "tb": 1 << 40,
}

// ParseSize parses a size such as "4.14 GiB" or "766.39 MiB" into bytes. Decimal-looking units
// (GB) are read as binary, as UNIT3D labels binary sizes.
func ParseSize(s string) (int64, error) {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) != 2 {
		return 0, fmt.Errorf("parse size %q: want a number and a unit", s)
	}
	n, err := strconv.ParseFloat(f[0], 64)
	if err != nil || n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, fmt.Errorf("parse size %q: bad number", s)
	}
	u, ok := sizeUnits[strings.ToLower(f[1])]
	if !ok {
		return 0, fmt.Errorf("parse size %q: unknown unit", s)
	}
	bytes := n*u + 0.5
	if bytes >= 1<<63 {
		return 0, fmt.Errorf("parse size %q: byte count overflows int64", s)
	}
	return int64(bytes), nil
}
