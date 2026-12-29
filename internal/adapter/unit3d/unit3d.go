// Package unit3d is the adapter for UNIT3D sites (written against v2.2.7).
package unit3d

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/rss2torznab/internal/adapter"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
)

// Window is how many items a UNIT3D RSS reply holds.
const Window = 50

// Flag label modes (site.flag_labels). UNIT3D 2.2.7 swaps the "Freeleech!" and "Double Upload!"
// labels in its RSS description, so a deployment says whether it trusts them.
const (
	ModeUnknown = "unknown"
	ModeTrusted = "trusted"
	ModeSwapped = "swapped"
)

const (
	labelDouble    = "Double Upload!"
	labelFreeleech = "Freeleech!"
)

// Adapter implements adapter.Adapter for UNIT3D. It holds the RSS key and never logs it.
type Adapter struct {
	base string
	key  string
	mode string
}

var _ adapter.Adapter = (*Adapter)(nil)

// New builds the adapter from site config.
func New(cfg config.Site) (*Adapter, error) {
	mode := cfg.FlagLabels
	if mode == "" {
		mode = ModeUnknown
	}
	switch mode {
	case ModeUnknown, ModeTrusted, ModeSwapped:
	default:
		return nil, fmt.Errorf("unit3d: flag_labels %q: want unknown, trusted or swapped", cfg.FlagLabels)
	}
	if cfg.BaseURL == "" || cfg.RSSKey == "" {
		return nil, errors.New("unit3d: base_url and rss_key are required")
	}
	return &Adapter{base: strings.TrimRight(cfg.BaseURL, "/"), key: cfg.RSSKey, mode: mode}, nil
}

// Name returns "unit3d".
func (a *Adapter) Name() string { return "unit3d" }

// FeedURL returns {base_url}/rss/{feed id}.{rss_key}. It carries the key: never log it.
func (a *Adapter) FeedURL(f adapter.FeedConfig) string {
	return a.base + "/rss/" + strconv.Itoa(f.ID) + "." + a.key
}

// DownloadURL returns {base_url}/torrent/download/{id}.{rss_key}. It carries the key: never log it.
func (a *Adapter) DownloadURL(id int64) string {
	return a.base + "/torrent/download/" + strconv.FormatInt(id, 10) + "." + a.key
}

// ValidateTorrent checks body is a bencoded torrent and returns the hex SHA-1 of its info
// dictionary.
func (a *Adapter) ValidateTorrent(body []byte) (string, error) { return infoHash(body) }

type rssDoc struct {
	XMLName xml.Name `xml:"rss"`
	Channel *struct {
		TTL   string    `xml:"ttl"`
		Items []rawItem `xml:"item"`
	} `xml:"channel"`
}

type rawItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	Author      string `xml:"author"`
	PubDate     string `xml:"pubDate"`
	Comments    string `xml:"comments"`
}

var (
	commentsID = regexp.MustCompile(`/torrents/(\d+)(?:[/?#]|$)`)
	linkID     = regexp.MustCompile(`/torrent/download/(\d+)(?:[./?#]|$)`)
	pubFormats = []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822}
)

// ParseFeed parses a UNIT3D RSS reply. It returns an error for anything that is not an RSS
// document, and for a feed whose items all fail to parse. An item that fails alone is skipped and
// counted in the log; FeedMeta.Items still counts it, so the poller's window check sees the full
// reply.
func (a *Adapter) ParseFeed(body []byte) (adapter.FeedMeta, []adapter.Item, error) {
	var doc rssDoc
	if err := xml.NewDecoder(bytes.NewReader(body)).Decode(&doc); err != nil {
		return adapter.FeedMeta{}, nil, errors.New("unit3d: reply is not an RSS feed")
	}
	if doc.Channel == nil {
		return adapter.FeedMeta{}, nil, errors.New("unit3d: RSS feed has no channel")
	}
	meta := adapter.FeedMeta{Items: len(doc.Channel.Items), Window: Window}
	if m, err := strconv.ParseInt(strings.TrimSpace(doc.Channel.TTL), 10, 64); m > 0 && (err == nil || errors.Is(err, strconv.ErrRange)) {
		meta.TTL = min(time.Duration(m), adapter.MaxFeedTTL/time.Minute) * time.Minute
	}
	items := make([]adapter.Item, 0, len(doc.Channel.Items))
	seen := make(map[int64]bool, len(doc.Channel.Items))
	skipped := 0
	for _, ri := range doc.Channel.Items {
		it, ok := a.item(ri)
		if !ok {
			skipped++
			continue
		}
		if !seen[it.TorrentID] {
			seen[it.TorrentID] = true
			items = append(items, it)
		}
	}
	if skipped > 0 {
		slog.Default().Warn("feed items skipped: unparseable", "skipped", skipped, "items", meta.Items)
	}
	if len(items) == 0 && meta.Items > 0 {
		return adapter.FeedMeta{}, nil, errors.New("unit3d: no item in the feed could be parsed")
	}
	return meta, items, nil
}

func (a *Adapter) item(ri rawItem) (adapter.Item, bool) {
	if len(ri.Title) > model.MaxTitleBytes {
		return adapter.Item{}, false
	}
	id := int64(0)
	cm := commentsID.FindStringSubmatch(ri.Comments)
	if cm != nil {
		id, _ = strconv.ParseInt(cm[1], 10, 64)
	} else if m := linkID.FindStringSubmatch(ri.Link); m != nil {
		id, _ = strconv.ParseInt(m[1], 10, 64)
	}
	title := strings.TrimSpace(ri.Title)
	if id <= 0 || title == "" {
		return adapter.Item{}, false
	}
	var pub time.Time
	for _, f := range pubFormats {
		if t, err := time.Parse(f, strings.TrimSpace(ri.PubDate)); err == nil {
			pub = t.UTC()
			break
		}
	}
	if pub.IsZero() {
		return adapter.Item{}, false
	}
	cat, typ, size, labels, ok := splitDescription(ri.Description)
	if !ok {
		return adapter.Item{}, false
	}
	n, err := adapter.ParseSize(size)
	if err != nil {
		return adapter.Item{}, false
	}
	it := adapter.Item{
		TorrentID: id, RawTitle: title, CategoryName: cat, Type: typ, SizeBytes: n, PublishedAt: pub,
		InfoURL: a.base + "/torrents/" + strconv.FormatInt(id, 10),
	}
	if cm != nil {
		it.InfoURL = strings.TrimSpace(ri.Comments)
	}
	if name, found := strings.CutPrefix(strings.TrimSpace(ri.Author), "Uploaded By "); found {
		name = strings.TrimSpace(name)
		if name != "" && !strings.EqualFold(name, "anonymous") {
			it.Uploader = &name
		}
	}
	a.applyLabels(&it, labels)
	return it, true
}

// splitDescription parses "{category} / {type} / {size}[ / label]...". It reads from the end, so a
// category that itself contains " / " survives.
func splitDescription(d string) (cat, typ, size string, labels []string, ok bool) {
	parts := strings.Split(strings.TrimSpace(d), " / ")
	for len(parts) > 0 {
		last := strings.TrimSpace(parts[len(parts)-1])
		if last != labelDouble && last != labelFreeleech {
			break
		}
		labels = append(labels, last)
		parts = parts[:len(parts)-1]
	}
	if len(parts) < 3 {
		return "", "", "", nil, false
	}
	n := len(parts)
	size, typ = strings.TrimSpace(parts[n-1]), strings.TrimSpace(parts[n-2])
	cat = strings.TrimSpace(strings.Join(parts[:n-2], " / "))
	return cat, typ, size, labels, cat != "" && typ != "" && size != ""
}

func (a *Adapter) applyLabels(it *adapter.Item, labels []string) {
	if a.mode == ModeUnknown {
		return
	}
	var double, free bool
	for _, l := range labels {
		switch l {
		case labelDouble:
			double = true
		case labelFreeleech:
			free = true
		}
	}
	fl, du := free, double
	if a.mode == ModeSwapped {
		fl, du = double, free
	}
	it.Freeleech, it.DoubleUpload = &fl, &du
}
