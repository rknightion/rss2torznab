package torznab

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rknightion/rss2torznab/internal/adapter"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/search"
)

const (
	xml0        = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"
	nsTorznab   = "http://torznab.com/schemas/2015/feed"
	nsNewznab   = "http://www.newznab.com/DTD/2010/feeds/attributes/"
	snapshotTTL = 30 * 24 * time.Hour
)

// esc escapes text for XML content or a double-quoted attribute. Invalid characters become U+FFFD.
func esc(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\t', '\n':
			b.WriteRune(r)
		default:
			if r < 0x20 || r == 0xFFFE || r == 0xFFFF || (r >= 0xD800 && r <= 0xDFFF) {
				r = utf8.RuneError
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

var categoryNames = map[int]string{search.CatSD: "TV/SD", search.CatHD: "TV/HD", search.CatUHD: "TV/UHD"}

func (s *Server) writeResults(w http.ResponseWriter, res search.Result) {
	var b strings.Builder
	b.WriteString(xml0)
	b.WriteString(`<rss version="2.0" xmlns:torznab="` + nsTorznab + `" xmlns:newznab="` + nsNewznab + "\">\n<channel>\n")
	b.WriteString("<title>rss2torznab</title>\n<description>rss2torznab</description>\n")
	b.WriteString(`<newznab:response offset="` + strconv.Itoa(res.Offset) + `" total="` + strconv.Itoa(res.Total) + "\"/>\n")
	for _, it := range res.Items {
		s.writeItem(&b, it)
	}
	b.WriteString("</channel>\n</rss>\n")
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) enclosureURL(it search.Item) string {
	q := url.Values{"apikey": {s.cfg.APIKey}, "form": {it.FormName()}}
	// The download then renames the grab to exactly this title. A one-off keeps its name, which Sonarr
	// matches to a special by title; a raw title (no form) is already the torrent's own.
	if s.d.Renamer != nil && it.Form != 0 && it.Form != model.FormOneOff {
		q.Set("name", it.Title)
	}
	return s.cfg.PublicURL + "/download/" + strconv.FormatInt(it.Release.TorrentID, 10) + "?" + q.Encode()
}

func (s *Server) writeItem(b *strings.Builder, it search.Item) {
	r := it.Release
	size := strconv.FormatInt(r.SizeBytes, 10)
	cat, _ := s.d.Search.CategoryOf(r.Type)
	enc := esc(s.enclosureURL(it))
	b.WriteString("<item>\n")
	b.WriteString("<title>" + esc(it.Title) + "</title>\n")
	b.WriteString(`<guid isPermaLink="false">` + esc(it.GUID()) + "</guid>\n")
	b.WriteString("<pubDate>" + r.PublishedAt.UTC().Format(time.RFC1123Z) + "</pubDate>\n")
	b.WriteString("<link>" + enc + "</link>\n")
	if infoURL := adapter.ReleaseInfoURL(s.cfg.SiteBaseURL, r.InfoURL, r.TorrentID); infoURL != "" {
		b.WriteString("<comments>" + esc(infoURL) + "</comments>\n")
	}
	b.WriteString("<size>" + size + "</size>\n")
	if name := categoryNames[cat]; name != "" {
		b.WriteString("<category>" + name + "</category>\n")
	}
	b.WriteString(`<enclosure url="` + enc + `" length="` + size + `" type="application/x-bittorrent"/>` + "\n")
	attr := func(name, value string) {
		b.WriteString(`<torznab:attr name="` + name + `" value="` + esc(value) + `"/>` + "\n")
	}
	attr("category", strconv.Itoa(cat))
	attr("size", size)
	seeders, peers := s.cfg.Seeders, s.cfg.Peers
	if sn := r.Snapshot; sn != nil && s.cfg.Now().Sub(sn.ObservedAt) <= snapshotTTL {
		seeders, peers = sn.Seeders, sn.Seeders+sn.Leechers
	}
	attr("seeders", strconv.Itoa(seeders))
	attr("peers", strconv.Itoa(peers))
	if r.Infohash != nil {
		attr("infohash", *r.Infohash)
	}
	if r.TVDBID != nil {
		attr("tvdbid", strconv.FormatInt(*r.TVDBID, 10))
	}
	if r.Internal != nil && *r.Internal {
		attr("tag", "internal")
	}
	// A flag is non-nil only when the site profile trusts the feed's labels.
	if r.Freeleech != nil {
		if *r.Freeleech {
			attr("downloadvolumefactor", "0")
		} else {
			attr("downloadvolumefactor", "1")
		}
	}
	if r.DoubleUpload != nil {
		if *r.DoubleUpload {
			attr("uploadvolumefactor", "2")
		} else {
			attr("uploadvolumefactor", "1")
		}
	}
	b.WriteString("</item>\n")
}
