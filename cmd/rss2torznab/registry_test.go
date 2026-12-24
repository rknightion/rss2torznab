package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/rknightion/rss2torznab/internal/adapter"
	"github.com/rknightion/rss2torznab/internal/adapter/unit3d"
	"github.com/rknightion/rss2torznab/internal/catalogue"
	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
	"github.com/rknightion/rss2torznab/internal/normalise"
	"github.com/rknightion/rss2torznab/internal/poller"
	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/search"
	"github.com/rknightion/rss2torznab/internal/store"
	"github.com/rknightion/rss2torznab/internal/telemetry/semconv"
	"github.com/rknightion/rss2torznab/internal/testutil"
	"github.com/rknightion/rss2torznab/internal/tracker"
)

// scripted answers each poll with the next body, or with a server error once they run out.
type scripted struct{ bodies []string }

func (s *scripted) Do(_ context.Context, _ tracker.Purpose, _ string, _ time.Duration, accept func([]byte) error) (tracker.Response, error) {
	if len(s.bodies) == 0 {
		return tracker.Response{Class: tracker.ClassTransient}, nil
	}
	body := []byte(s.bodies[0])
	s.bodies = s.bodies[1:]
	return tracker.Response{Status: 200, Body: body, Class: tracker.ClassOK}, accept(body)
}

func fullFeed(from int, at time.Time) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel><title>t</title>`)
	for i := range unit3d.Window {
		id := from + i
		fmt.Fprintf(&b, `<item><title>Show %d S01E01 [720p]</title><link>https://tracker.example.invalid/torrent/download/%d.K</link>`+
			`<description>Soaps / HD720p / 1.00 GiB</description><author>Uploaded By u</author><pubDate>%s</pubDate>`+
			`<comments>https://tracker.example.invalid/torrents/%d</comments></item>`, id, id, at.Add(-time.Duration(i)*time.Minute).Format(time.RFC1123Z), id)
	}
	b.WriteString("</channel></rss>")
	return b.String()
}

type instrument struct{ kind, unit, attributes string }

// declared reads the metric table of docs/telemetry.md, which Weaver generates from the registry
// with the imported shared definitions resolved; `just semconv-check` keeps the two in step.
func declared(t *testing.T) map[string]instrument {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "telemetry.md"))
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("(?m)^\\| `([^`]+)` \\| (counter|gauge|histogram|updowncounter) \\| `([^`]*)` \\| ([^|]*) \\|")
	out := map[string]instrument{}
	for _, m := range row.FindAllStringSubmatch(string(doc), -1) {
		var attrs []string
		for _, a := range strings.Split(m[4], ",") {
			if a = strings.Trim(a, " `"); a != "" {
				attrs = append(attrs, a)
			}
		}
		slices.Sort(attrs)
		out[m[1]] = instrument{m[2], m[3], strings.Join(attrs, " ")}
	}
	return out
}

// registered collects the service's own instruments with the attribute keys seen on them.
func registered(t *testing.T, r *sdkmetric.ManualReader) map[string]instrument {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]instrument{}
	keys := map[string]map[string]bool{}
	for _, s := range rm.ScopeMetrics {
		if !strings.HasPrefix(s.Scope.Name, "github.com/rknightion/rss2torznab/") {
			continue
		}
		for _, m := range s.Metrics {
			if keys[m.Name] == nil {
				keys[m.Name] = map[string]bool{}
			}
			add := func(set attribute.Set) {
				for _, kv := range set.ToSlice() {
					keys[m.Name][string(kv.Key)] = true
				}
			}
			var kind string
			switch d := m.Data.(type) {
			case metricdata.Sum[int64]:
				kind = "counter"
				for _, p := range d.DataPoints {
					add(p.Attributes)
				}
			case metricdata.Gauge[int64]:
				kind = "gauge"
				for _, p := range d.DataPoints {
					add(p.Attributes)
				}
			case metricdata.Gauge[float64]:
				kind = "gauge"
				for _, p := range d.DataPoints {
					add(p.Attributes)
				}
			case metricdata.Histogram[float64]:
				kind = "histogram"
				for _, p := range d.DataPoints {
					add(p.Attributes)
				}
			default:
				t.Fatalf("%s: unhandled data %T", m.Name, d)
			}
			kinds[m.Name] = instrument{kind: kind, unit: m.Unit}
		}
	}
	for name, i := range kinds {
		i.attributes = strings.Join(slices.Sorted(maps.Keys(keys[name])), " ")
		kinds[name] = i
	}
	return kinds
}

// TestInstrumentsMatchTheRegistry drives every part that records a metric, then compares the names,
// kinds, units and attributes with the registry in both directions.
func TestInstrumentsMatchTheRegistry(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	gate, err := ratelimit.New(ctx, config.MinGap, ratelimit.SystemClock{}, st, "fp")
	if err != nil {
		t.Fatal(err)
	}
	sonarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"id":1,"title":"Harbour Lights","tvdbId":1001,"seriesType":"standard"}]`))
	}))
	t.Cleanup(sonarr.Close)
	cat := catalogue.New(st, sonarr.URL, "PLACEHOLDERKEY")
	m := newMetrics(st, gate, cat)

	// The tracker client, for its request and gate wait instruments.
	feed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(feed.Close)
	if _, err := tracker.NewClient(gate, tracker.Options{}).Do(ctx, tracker.PurposePoll, feed.URL, 0, nil); err != nil {
		t.Fatal(err)
	}

	// The catalogue: one refresh, then Run for its last success.
	if err := cat.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	catDone := make(chan struct{})
	go func() { defer close(catDone); cat.Run(ctx, time.Hour, time.Hour) }()

	// One poller: a good poll that leaves a gap, then a failed one.
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	clk := testutil.NewFakeClock(now)
	if err := st.SaveFeedState(ctx, store.FeedState{Feed: "latest", LastSuccessAt: now.Add(-3 * time.Hour), LastIDs: []int64{1}}); err != nil {
		t.Fatal(err)
	}
	ad, err := unit3d.New(config.Site{BaseURL: "https://tracker.example.invalid", RSSKey: "PLACEHOLDERKEY"})
	if err != nil {
		t.Fatal(err)
	}
	p := poller.New(poller.Config{
		Feed:    adapter.FeedConfig{Name: "latest", ID: 1, Interval: time.Hour},
		Adapter: ad, Client: &scripted{bodies: []string{fullFeed(101, now)}}, Store: st, Clock: clk,
		Keys: func(r model.Release) model.Keys { return model.Keys{NameFold: r.RawTitle} },
		Rand: func() float64 { return 0.5 },
	})
	pollDone := make(chan struct{})
	go func() { defer close(pollDone); _ = p.Run(ctx) }()
	clk.WaitForWaiters(t, 1)
	clk.Advance(poller.StartDelayMax)
	clk.WaitForWaiters(t, 1)
	clk.Advance(2 * time.Hour)
	clk.WaitForWaiters(t, 1)

	// The counters the service itself records.
	m.Query("caps", "ok")
	m.Download("ok")
	m.Rename("renamed")

	want := declared(t)
	// The callbacks of the two Run loops register asynchronously.
	got := registered(t, reader)
	for deadline := time.Now().Add(5 * time.Second); !maps.Equal(got, want) && time.Now().Before(deadline); got = registered(t, reader) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-pollDone
	<-catDone

	for name, w := range want {
		if g, ok := got[name]; !ok {
			t.Errorf("%s is in the registry but not registered", name)
		} else if g != w {
			t.Errorf("%s is %+v, registry says %+v", name, g, w)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s is registered but not in the registry", name)
		}
	}
}

func gaugeInt64(t *testing.T, r *sdkmetric.ManualReader, name string) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, s := range rm.ScopeMetrics {
		for _, m := range s.Metrics {
			if m.Name == name {
				g, ok := m.Data.(metricdata.Gauge[int64])
				if !ok || len(g.DataPoints) != 1 {
					t.Fatalf("%s: unexpected data %#v", name, m.Data)
				}
				return g.DataPoints[0].Value
			}
		}
	}
	t.Fatalf("%s not collected", name)
	return 0
}

func TestUnplacedReleasesGauge(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	ctx := context.Background()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	gate, err := ratelimit.New(ctx, config.MinGap, ratelimit.SystemClock{}, st, "fp")
	if err != nil {
		t.Fatal(err)
	}
	newMetrics(st, gate, nil)

	prof, err := normalise.ProfileFromConfig(config.Site{ReleaseGroup: "EXAMPLEGRP"})
	if err != nil {
		t.Fatal(err)
	}
	keys := func(r model.Release) model.Keys { return normalise.Parse(r, prof).Keys() }
	srch := search.New(st, normalise.Fold, renderer{prof}, nil, search.Options{
		TypeCategories: map[string]int{"HD1080p": search.CatHD},
	})

	if got := gaugeInt64(t, reader, semconv.ReleasesUnplacedName); got != 0 {
		t.Fatalf("empty store unplaced = %d, want 0", got)
	}

	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	if _, err := st.UpsertFeedItems(ctx, []model.Release{{
		TorrentID: 1, RawTitle: "Harbour Lights S01E01 [1080p]", Type: "HD1080p",
		PublishedAt: now, FirstSeenAt: now, LastSeenAt: now, Source: "feed:latest",
	}}, keys); err != nil {
		t.Fatal(err)
	}
	if got := gaugeInt64(t, reader, semconv.ReleasesUnplacedName); got != 0 {
		t.Fatalf("placed release unplaced = %d, want 0", got)
	}

	if _, err := st.UpsertFeedItems(ctx, []model.Release{{
		TorrentID: 2, RawTitle: "Plain Title No Columns", Type: "HD1080p",
		PublishedAt: now.Add(time.Minute), FirstSeenAt: now, LastSeenAt: now, Source: "feed:latest",
	}}, keys); err != nil {
		t.Fatal(err)
	}
	if got := gaugeInt64(t, reader, semconv.ReleasesUnplacedName); got != 1 {
		t.Fatalf("after unplaced release = %d, want 1", got)
	}

	for _, p := range []search.Params{{T: "search", Q: "Plain"}, {T: "search"}} {
		res, err := srch.Do(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		if res.Total == 0 {
			t.Fatalf("search %+v returned 0 items", p)
		}
	}
	if got := gaugeInt64(t, reader, semconv.ReleasesUnplacedName); got != 1 {
		t.Fatalf("after searching unplaced = %d, want 1", got)
	}
}
