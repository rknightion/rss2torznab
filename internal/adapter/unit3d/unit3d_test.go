package unit3d

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/rss2torznab/internal/adapter"
	"github.com/rknightion/rss2torznab/internal/config"
)

const key = "PLACEHOLDERKEY"

func newAdapter(t testing.TB, mode string) *Adapter {
	t.Helper()
	a, err := New(config.Site{BaseURL: "https://tracker.example.invalid", RSSKey: key, FlagLabels: mode})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func fixture(t testing.TB) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/feed.xml")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestURLs(t *testing.T) {
	for _, base := range []string{"https://tracker.example.invalid", "https://tracker.example.invalid/"} {
		a, err := New(config.Site{BaseURL: base, RSSKey: key})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := a.FeedURL(adapter.FeedConfig{Name: "latest", ID: 7}), "https://tracker.example.invalid/rss/7."+key; got != want {
			t.Errorf("FeedURL = %q, want %q", got, want)
		}
		if got, want := a.DownloadURL(900101), "https://tracker.example.invalid/torrent/download/900101."+key; got != want {
			t.Errorf("DownloadURL = %q, want %q", got, want)
		}
	}
}

func TestNewRejectsBadFlagMode(t *testing.T) {
	if _, err := New(config.Site{BaseURL: "https://tracker.example.invalid", RSSKey: key, FlagLabels: "sideways"}); err == nil {
		t.Fatal("want an error for an unknown flag mode")
	}
	if _, err := New(config.Site{BaseURL: "https://tracker.example.invalid", RSSKey: key}); err != nil {
		t.Fatalf("empty mode means unknown: %v", err)
	}
}

func TestParseFeedFixture(t *testing.T) {
	meta, items, err := newAdapter(t, "unknown").ParseFeed(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if meta.TTL != 2*time.Hour || meta.Items != 6 || meta.Window != 50 {
		t.Errorf("meta = %+v", meta)
	}
	if len(items) != 6 {
		t.Fatalf("got %d items, want 6", len(items))
	}
	user := "testuploader"
	want := []adapter.Item{
		{TorrentID: 900101, RawTitle: "Harbour Lights S12E034 (Nov 29 2026) [1080p mp4 subs]", CategoryName: "Soaps", Type: "HD1080p",
			SizeBytes: 1299227607, Uploader: &user, PublishedAt: time.Date(2026, 11, 29, 11, 30, 0, 0, time.UTC),
			InfoURL: "https://tracker.example.invalid/torrents/900101"},
		{TorrentID: 900104, RawTitle: "Evening Bulletin (29th Nov 2026) [SD]", CategoryName: "News", Type: "SD",
			SizeBytes: 432013312, PublishedAt: time.Date(2026, 11, 28, 21, 0, 0, 0, time.UTC),
			InfoURL: "https://tracker.example.invalid/torrents/900104"},
		{TorrentID: 900105, RawTitle: "Moor Rescue S01E002 [2160p]", CategoryName: "Documentaries", Type: "HD2160p",
			SizeBytes: 5390183956, Uploader: &user, PublishedAt: time.Date(2026, 11, 28, 20, 45, 0, 0, time.UTC),
			InfoURL: "https://tracker.example.invalid/torrents/900105"},
		{TorrentID: 900106, RawTitle: "Cup Final Highlights (28 Nov 2026) [720p]", CategoryName: "Sport / Rugby", Type: "HD720p",
			SizeBytes: 2254857830, Uploader: &user, PublishedAt: time.Date(2026, 11, 28, 19, 0, 0, 0, time.UTC),
			InfoURL: "https://tracker.example.invalid/torrents/900106"},
	}
	byID := map[int64]adapter.Item{}
	for _, it := range items {
		byID[it.TorrentID] = it
	}
	for _, w := range want {
		got, ok := byID[w.TorrentID]
		if !ok {
			t.Errorf("item %d missing", w.TorrentID)
			continue
		}
		if got.Uploader != nil && w.Uploader != nil {
			if *got.Uploader != *w.Uploader {
				t.Errorf("%d uploader = %q", w.TorrentID, *got.Uploader)
			}
			got.Uploader, w.Uploader = nil, nil
		}
		if (got.Uploader == nil) != (w.Uploader == nil) {
			t.Errorf("%d uploader = %v, want %v", w.TorrentID, got.Uploader, w.Uploader)
		}
		if got.Freeleech != nil || got.DoubleUpload != nil {
			t.Errorf("%d flags must be nil in unknown mode", w.TorrentID)
		}
		got.Uploader, w.Uploader = nil, nil
		if got != w {
			t.Errorf("item %d =\n %+v\nwant\n %+v", w.TorrentID, got, w)
		}
	}
}

func TestParseFeedInfoURL(t *testing.T) {
	const canonical = "https://tracker.example.invalid/torrents/900101"
	const sameSite = "http://TRACKER.example.invalid/torrents/900101#details"
	original := string(fixture(t))
	for _, tt := range []struct{ name, link, want string }{
		{"other host", "https://other.example.invalid/torrents/900101", canonical},
		{"other scheme", "javascript:", canonical},
		{"site link", sameSite, sameSite},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := strings.Replace(original, "<comments>"+canonical+"</comments>", "<comments>"+tt.link+"</comments>", 1)
			_, items, err := newAdapter(t, "unknown").ParseFeed([]byte(body))
			if err != nil || len(items) == 0 || items[0].TorrentID != 900101 {
				t.Fatalf("could not read the first release: %v", err)
			}
			if got := items[0].InfoURL; got != tt.want {
				t.Errorf("feed info link = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFlagLabelModes(t *testing.T) {
	type flags struct{ fl, du bool }
	cases := []struct {
		mode string
		want map[int64]flags // torrent id -> (freeleech, double upload)
	}{
		{"trusted", map[int64]flags{900101: {false, false}, 900102: {false, true}, 900103: {true, true}, 900105: {true, false}}},
		{"swapped", map[int64]flags{900101: {false, false}, 900102: {true, false}, 900103: {true, true}, 900105: {false, true}}},
	}
	for _, c := range cases {
		t.Run(c.mode, func(t *testing.T) {
			_, items, err := newAdapter(t, c.mode).ParseFeed(fixture(t))
			if err != nil {
				t.Fatal(err)
			}
			seen := 0
			for _, it := range items {
				w, ok := c.want[it.TorrentID]
				if !ok {
					continue
				}
				seen++
				if it.Freeleech == nil || it.DoubleUpload == nil {
					t.Fatalf("%d: flags must be set when labels are trusted", it.TorrentID)
				}
				if *it.Freeleech != w.fl || *it.DoubleUpload != w.du {
					t.Errorf("%d: freeleech=%v doubleupload=%v, want %v %v", it.TorrentID, *it.Freeleech, *it.DoubleUpload, w.fl, w.du)
				}
			}
			if seen != len(c.want) {
				t.Errorf("checked %d items, want %d", seen, len(c.want))
			}
		})
	}
}

func TestKeyNeverInParsedFields(t *testing.T) {
	_, items, err := newAdapter(t, "trusted").ParseFeed(fixture(t))
	if err != nil || len(items) == 0 {
		t.Fatalf("items %d, err %v", len(items), err)
	}
	if s := fmt.Sprintf("%+v", items); strings.Contains(s, key) {
		t.Fatalf("parsed items contain the key: %s", s)
	}
}

func TestParseFeedRejects(t *testing.T) {
	item := func(id, desc string) string {
		return "<item><title>T " + id + "</title><link>https://tracker.example.invalid/torrent/download/" + id + ".K</link><description>" + desc +
			"</description><pubDate>Sun, 29 Nov 2026 11:30:00 +0000</pubDate><comments>https://tracker.example.invalid/torrents/" + id + "</comments></item>"
	}
	rss := func(items ...string) string {
		return "<?xml version=\"1.0\"?><rss version=\"2.0\"><channel><title>x</title>" + strings.Join(items, "") + "</channel></rss>"
	}
	cases := []struct {
		name string
		body string
		ok   bool
		n    int
	}{
		{"html page", "<!DOCTYPE html><html><head><title>Just a moment...</title></head><body>Attention Required</body></html>", false, 0},
		{"empty", "", false, 0},
		{"json", "{\"error\":\"banned\"}", false, 0},
		{"truncated xml", rss(item("1", "A / HD / 1 GiB"))[:80], false, 0},
		{"atom feed", "<feed xmlns=\"http://www.w3.org/2005/Atom\"></feed>", false, 0},
		{"rss without channel", "<rss version=\"2.0\"></rss>", false, 0},
		{"valid empty channel", rss(), true, 0},
		{"every item unparseable", rss(item("1", "no description shape")), false, 0},
		{"NaN size", rss(item("1", "Soaps / SD / NaN GiB")), false, 0},
		{"overflowing size", rss(item("1", "Soaps / SD / 8388608 TiB")), false, 0},
		{"zero size", rss(item("1", "Soaps / SD / 0 B")), true, 1},
		{"one bad item is skipped", rss(item("1", "no description shape"), item("2", "Soaps / HD720p / 1 GiB")), true, 1},
		{"duplicate ids are kept once", rss(item("2", "Soaps / HD720p / 1 GiB"), item("2", "Soaps / HD720p / 1 GiB")), true, 1},
		{"id from link when comments lack it", strings.Replace(rss(item("3", "Soaps / SD / 1 GiB")), "/torrents/3", "/elsewhere/3", 1), true, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			meta, items, err := newAdapter(t, "unknown").ParseFeed([]byte(c.body))
			if (err == nil) != c.ok {
				t.Fatalf("err = %v, want ok=%v", err, c.ok)
			}
			if c.ok && len(items) != c.n {
				t.Fatalf("got %d items, want %d (meta %+v)", len(items), c.n, meta)
			}
		})
	}
}

func TestParseFeedTorrentIDRange(t *testing.T) {
	const maxID = "9223372036854775807"
	const overflowID = "9223372036854775808"
	const feed = `<rss><channel><item><title>T</title>
<comments>https://tracker.example.invalid/torrents/%s</comments>
<link>https://tracker.example.invalid/torrent/download/%s.PLACEHOLDERKEY</link>
<description>Soaps / SD / 1 GiB</description>
<pubDate>Sun, 29 Nov 2026 11:30:00 +0000</pubDate></item></channel></rss>`
	for _, c := range []struct {
		name, commentsID, linkID string
		wantID                   int64
	}{
		{"comments in range", maxID, "3", 1<<63 - 1},
		{"link in range", "", maxID, 1<<63 - 1},
		{"comments overflow", overflowID, "3", 0},
		{"link overflow", "", overflowID, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := fmt.Sprintf(feed, c.commentsID, c.linkID)
			_, items, err := newAdapter(t, "unknown").ParseFeed([]byte(body))
			if c.wantID == 0 {
				if err == nil {
					t.Fatal("overflowing torrent ID was accepted")
				}
				return
			}
			if err != nil || len(items) != 1 {
				t.Fatalf("got %d items and err %v, want one item", len(items), err)
			}
			if got := items[0].TorrentID; got != c.wantID {
				t.Errorf("torrent ID = %d, want %d", got, c.wantID)
			}
		})
	}
}

func TestParseFeedTitleLength(t *testing.T) {
	item := func(id int, title string) string {
		return fmt.Sprintf("<item><title>%s</title><comments>https://tracker.example.invalid/torrents/%d</comments>"+
			"<description>Soaps / SD / 1 GiB</description><pubDate>Sun, 29 Nov 2026 11:30:00 +0000</pubDate></item>", title, id)
	}
	title := strings.Repeat("é", 512)
	body := "<rss><channel>" + item(1, title) + item(2, title+"x") + "</channel></rss>"
	meta, items, err := newAdapter(t, "unknown").ParseFeed([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Items != 2 || len(items) != 1 {
		t.Fatalf("feed reported %d items and returned %d, want 2 reported and 1 returned", meta.Items, len(items))
	}
	if items[0].TorrentID != 1 || items[0].RawTitle != title {
		t.Fatal("the title at the length limit was not retained")
	}
}

func TestParseFeedItemsCountsEveryElement(t *testing.T) {
	body := "<rss><channel><item><title>x</title><description>bad</description></item><item><title>Y</title><link>https://h/torrent/download/5.K</link><description>Soaps / SD / 1 GiB</description><pubDate>Sun, 29 Nov 2026 11:30:00 +0000</pubDate></item></channel></rss>"
	meta, items, err := newAdapter(t, "unknown").ParseFeed([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Items != 2 || len(items) != 1 || items[0].TorrentID != 5 {
		t.Fatalf("meta %+v items %+v: Items must count the raw elements so the gap check sees a full window", meta, items)
	}
}

const infoDict = "d6:lengthi12345e4:name9:Test.file12:piece lengthi16384e6:pieces20:AAAAAAAAAAAAAAAAAAAAe"
const wantHash = "555ba7a8841b20e32030c3ca0bde7f5de7cd6b24" // sha1sum of infoDict

func TestValidateTorrent(t *testing.T) {
	good := "d8:announce34:http://tracker.example.invalid/ann4:info" + infoDict + "e"
	cases := []struct {
		name string
		body string
		hash string
	}{
		{"valid", good, wantHash},
		{"info key sorts first", "d4:info" + infoDict + "8:announce3:abce", wantHash},
		{"trailing bytes are tolerated", good + "\n", wantHash},
		{"truncated", good[:len(good)-12], ""},
		{"empty", "", ""},
		{"html", "<html>blocked</html>", ""},
		{"list at the top", "l4:infoe", ""},
		{"no info", "d8:announce3:abce", ""},
		{"info not a dict", "d4:infoi3ee", ""},
		{"string longer than body", "d4:info999999999:abce", ""},
		{"negative string length", "d4:info-1:abce", ""},
		{"string length over max int32", "d4:info2147483648:abce", ""},
		{"string length max int64", "d4:info9223372036854775807:abce", ""},
		{"string length over 18 digits", "d4:info1000000000000000000:abce", ""},
		{"leading zero integer", "d1:ai03e4:info" + infoDict + "e", ""},
		{"negative zero", "d1:ai-0e4:info" + infoDict + "e", ""},
		{"non-string key", "di1e1:a4:info" + infoDict + "e", ""},
		{"nesting bomb", "d1:a" + strings.Repeat("l", 100000) + strings.Repeat("e", 100000) + "4:info" + infoDict + "e", ""},
	}
	a := newAdapter(t, "unknown")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := a.ValidateTorrent([]byte(c.body))
			if c.hash == "" {
				if err == nil {
					t.Fatalf("want an error, got hash %q", got)
				}
				return
			}
			if err != nil || got != c.hash {
				t.Fatalf("hash = %q, err = %v; want %q", got, err, c.hash)
			}
		})
	}
}

func FuzzParseFeed(f *testing.F) {
	f.Add(fixture(f))
	f.Add([]byte("<rss><channel><item><title>x</title></item></channel></rss>"))
	f.Add([]byte("<!DOCTYPE html><html></html>"))
	f.Add([]byte(""))
	a := newAdapter(f, "swapped")
	f.Fuzz(func(t *testing.T, body []byte) {
		meta, items, err := a.ParseFeed(body)
		if err != nil {
			return
		}
		if meta.Items < len(items) {
			t.Fatalf("meta.Items %d below parsed %d", meta.Items, len(items))
		}
		seen := map[int64]bool{}
		for _, it := range items {
			if it.TorrentID <= 0 || it.RawTitle == "" || it.SizeBytes < 0 || seen[it.TorrentID] {
				t.Fatalf("bad item %+v", it)
			}
			seen[it.TorrentID] = true
		}
	})
}

func FuzzBencode(f *testing.F) {
	f.Add([]byte("d8:announce34:http://tracker.example.invalid/ann4:info" + infoDict + "e"))
	f.Add([]byte("d4:infod4:name1:aee"))
	f.Add([]byte("i-0e"))
	f.Add([]byte("l" + strings.Repeat("l", 200)))
	f.Add([]byte("99999999999999999999:x"))
	a := newAdapter(f, "unknown")
	f.Fuzz(func(t *testing.T, body []byte) {
		h, err := a.ValidateTorrent(body)
		if err == nil && len(h) != 40 {
			t.Fatalf("infohash %q is not 40 hex characters", h)
		}
	})
}
